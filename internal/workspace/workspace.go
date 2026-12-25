// Package workspace implements the restricted SSH file operations. No shell is
// involved. Every operation is relative to a pinned directory handle.
package workspace

import (
	"agentbridge/internal/profile"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

const MaxFile = 8 << 20

var (
	Denied   = errors.New("拒绝访问：请检查目录授权、路径、链接或文件类型")
	Conflict = errors.New("文件版本已变化，请重新读取")
	TooLarge = errors.New("文件过大或目录条目过多")
)

type mount struct {
	root     *os.Root
	writable bool
}
type Set struct {
	mu     sync.Mutex
	mounts map[string]mount
	shares map[string]string // SFTP virtual directory -> mount ID
}

func (s *Set) Close() {
	for _, m := range s.mounts {
		m.root.Close()
	}
}

func Overlap(a, b string) bool {
	for _, pair := range [][2]string{{a, b}, {b, a}} {
		rel, e := filepath.Rel(strings.ToLower(filepath.Clean(pair[0])), strings.ToLower(filepath.Clean(pair[1])))
		if e == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}

func ID() string { var b [4]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }

// Avoid drive roots, UNC paths, ambiguous aliases and reparse points in any
// component, including the selected directory itself.
func Check(path string, protected []string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.HasPrefix(path, `\\`) || filepath.Dir(path) == path {
		return Denied
	}
	for _, p := range protected {
		if Overlap(path, p) {
			return errors.New("不能授权应用数据、程序自身或重叠目录")
		}
	}
	for part := path; part != filepath.Dir(part); part = filepath.Dir(part) {
		info, e := os.Lstat(part)
		if e != nil || !info.IsDir() || link(info) {
			return Denied
		}
	}
	return canonical(path)
}

func Open(folders []profile.Folder, protected ...string) (*Set, error) {
	s := &Set{mounts: make(map[string]mount), shares: make(map[string]string)}
	for i, f := range folders {
		for _, prev := range folders[:i] {
			if Overlap(prev.Path, f.Path) {
				s.Close()
				return nil, errors.New("授权目录不能重复或嵌套")
			}
		}
		if !f.Enabled {
			continue
		}
		if err := Check(f.Path, protected); err != nil {
			s.Close()
			return nil, fmt.Errorf("%s %w", f.Path, err)
		}
		root, err := os.OpenRoot(f.Path)
		if err != nil {
			s.Close()
			return nil, err
		}
		s.mounts[f.ID] = mount{root, f.Writable}
		// Include disabled folders when disambiguating. Toggling one share
		// must never make its old name refer to a different directory.
		name := filepath.Base(f.Path)
		for _, other := range folders {
			if other.ID != f.ID && strings.EqualFold(name, filepath.Base(other.Path)) {
				name += "-" + f.ID
				break
			}
		}
		s.share(f.ID, name)
	}
	return s, nil
}

func valid(name string) bool {
	if !utf8.ValidString(name) || len(name) > 4096 || !fs.ValidPath(name) || !filepath.IsLocal(name) || strings.ContainsAny(name, "\\:*?\"<>|\x00") {
		return false
	}
	for _, p := range strings.Split(name, "/") {
		if strings.HasSuffix(p, " ") || strings.HasSuffix(p, ".") || strings.HasPrefix(strings.ToLower(p), ".agentbridge-") {
			return false
		}
		for _, r := range p {
			if r < 32 {
				return false
			}
		}
	}
	return true
}

func inspect(root *os.Root, path string, allowNew bool) (os.FileInfo, error) {
	if path == "." {
		return root.Stat(".")
	}
	if !valid(path) {
		return nil, Denied
	}
	parts := strings.Split(path, "/")
	var info os.FileInfo
	for i := range parts {
		fi, e := root.Lstat(filepath.Join(parts[:i+1]...))
		if allowNew && i == len(parts)-1 && errors.Is(e, fs.ErrNotExist) {
			return nil, nil
		}
		if e != nil || link(fi) || i < len(parts)-1 && !fi.IsDir() {
			return nil, Denied
		}
		info = fi
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return nil, Denied
	}
	return info, nil
}

type entry struct {
	Name string
	Dir  bool
	Size int64
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
func regular(root *os.Root, name string, info os.FileInfo) (*os.File, error) {
	if info == nil || !info.Mode().IsRegular() {
		return nil, Denied
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, Denied
	}
	fi, e := f.Stat()
	if e != nil || !os.SameFile(info, fi) || !unique(f) {
		f.Close()
		return nil, Denied
	}
	return f, nil
}

func read(root *os.Root, name string, info os.FileInfo) ([]byte, error) {
	f, err := regular(root, name, info)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxFile+1))
	if err != nil {
		return nil, Denied
	}
	if len(data) > MaxFile {
		return nil, TooLarge
	}
	return data, nil
}

// Do serializes writes and compares the client's preimage before committing.
// The version must be "new" for a new file, or its previous SHA-256.
func (s *Set) Do(op, target, version string, data []byte) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, name, has := strings.Cut(target, "/")
	m, ok := s.mounts[id]
	if !ok || !has && op != "list" {
		return nil, Denied
	}
	if !has {
		name = "."
	}
	if name == "." && op != "list" {
		return nil, Denied
	}
	r := m.root
	info, e := inspect(r, name, op == "write" || op == "mkdir")
	if e != nil {
		return nil, e
	}
	local := filepath.FromSlash(name)
	switch op {
	case "list":
		if !info.IsDir() {
			return nil, Denied
		}
		d, err := r.Open(local)
		if err != nil {
			return nil, Denied
		}
		defer d.Close()
		files, err := d.ReadDir(4097)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, Denied
		}
		if len(files) > 4096 {
			return nil, TooLarge
		}
		out := []entry{}
		for _, f := range files {
			if !valid(f.Name()) {
				continue
			}
			fi, err := f.Info()
			if err == nil && !link(fi) && (fi.IsDir() || fi.Mode().IsRegular()) {
				out = append(out, entry{f.Name(), fi.IsDir(), fi.Size()})
			}
		}
		slices.SortFunc(out, func(a, b entry) int { return strings.Compare(a.Name, b.Name) })
		return json.Marshal(out)
	case "read":
		return read(r, local, info)
	}
	if !m.writable {
		return nil, Denied
	}
	switch op {
	case "mkdir":
		if info != nil || r.Mkdir(local, 0700) != nil {
			return nil, Denied
		}
	case "write", "delete":
		if len(data) > MaxFile {
			return nil, TooLarge
		}
		if info == nil {
			if version != "new" {
				return nil, Conflict
			}
		} else {
			prev, err := read(r, local, info)
			if err != nil {
				return nil, err
			}
			if digest(prev) != version {
				return nil, Conflict
			}
		}
		if op == "delete" {
			if info == nil || r.Remove(local) != nil {
				return nil, Denied
			}
			break
		}
		tmp := filepath.Join(filepath.Dir(local), ".agentbridge-"+ID()+ID())
		f, err := r.OpenFile(tmp, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			return nil, Denied
		}
		defer r.Remove(tmp)
		_, err = f.Write(data)
		if err == nil {
			err = f.Sync()
		}
		ce := f.Close()
		if err != nil || ce != nil {
			return nil, Denied
		}
		if info == nil {
			if r.Link(tmp, local) != nil {
				return nil, Conflict
			}
		} else {
			now, err := r.Lstat(local)
			if err != nil || !os.SameFile(now, info) || now.Size() != info.Size() || !now.ModTime().Equal(info.ModTime()) {
				return nil, Conflict
			}
			if r.Rename(tmp, local) != nil {
				return nil, Denied
			}
		}
		return []byte(digest(data) + "\n"), nil
	default:
		return nil, Denied
	}
	return []byte("OK\n"), nil
}
