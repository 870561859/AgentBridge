package workspace

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/pkg/sftp"
)

func (s *Set) share(id, name string) {
	if !valid(name) || len(name) > 220 {
		name = "folder-" + id
	}
	for candidate := name; ; candidate += "-" + id {
		found := false
		for other := range s.shares {
			if strings.EqualFold(other, candidate) {
				found = true
				break
			}
		}
		if !found {
			s.shares[candidate] = id
			return
		}
	}
}

// Shares associates visible SFTP names with the existing SSH directory IDs.
func (s *Set) Shares() map[string]string { return maps.Clone(s.shares) }

// Observe reports only operation labels, byte counts and completion state.
type Observe func(action string) func(bytes int64, done bool, err error)

type remote struct {
	*Set
	ctx     context.Context
	observe Observe
	slots   chan struct{}
}

func (s *Set) Handlers(ctx context.Context, observe Observe) sftp.Handlers {
	h := &remote{s, ctx, observe, make(chan struct{}, 32)}
	return sftp.Handlers{FileGet: h, FilePut: h, FileCmd: h, FileList: h}
}

// The SFTP path is always a virtual name, never a native path. All disk
// operations below are rooted at the same handles as the exec protocol.
type location struct {
	mount
	name string
	info fs.FileInfo
}

func (h *remote) locate(p string, writing, allowNew bool) (location, error) {
	if h.ctx.Err() != nil || !strings.HasPrefix(p, "/") {
		return location{}, sftp.ErrSSHFxPermissionDenied
	}
	share, name, child := strings.Cut(p[1:], "/")
	id, ok := h.shares[share]
	if !ok {
		return location{}, os.ErrNotExist
	}
	m := h.mounts[id]
	if writing && (!m.writable || !child || name == ".") {
		return location{}, sftp.ErrSSHFxPermissionDenied
	}
	if !child {
		name = "."
	}
	info, err := inspect(m.root, name, true)
	if err != nil {
		return location{}, sftp.ErrSSHFxPermissionDenied
	}
	if info == nil && !allowNew {
		return location{}, os.ErrNotExist
	}
	return location{m, filepath.FromSlash(name), info}, nil
}

type virtualInfo struct {
	name     string
	size     int64
	mode     fs.FileMode
	modified time.Time
}

func (i virtualInfo) Name() string       { return i.name }
func (i virtualInfo) Size() int64        { return i.size }
func (i virtualInfo) Mode() fs.FileMode  { return i.mode }
func (i virtualInfo) ModTime() time.Time { return i.modified }
func (i virtualInfo) IsDir() bool        { return i.mode.IsDir() }
func (i virtualInfo) Sys() any           { return nil }

func entryInfo(name string, fi fs.FileInfo, writable bool) fs.FileInfo {
	item := virtualInfo{name: name, mode: fs.ModeDir | 0555, modified: time.Unix(0, 0)}
	if fi != nil {
		item.mode = fi.Mode()
		item.size = fi.Size()
		item.modified = fi.ModTime()
	} else if writable {
		item.mode |= 0200
	}
	if !writable {
		item.mode &^= 0222
	}
	return item
}

type listing struct {
	items   []fs.FileInfo
	release func()
}

func (d *listing) ListAt(dst []os.FileInfo, off int64) (int, error) {
	if off < 0 || off >= int64(len(d.items)) {
		return 0, io.EOF
	}
	n := copy(dst, d.items[off:])
	if n < len(dst) {
		return n, io.EOF
	}
	return n, nil
}
func (d *listing) Close() error {
	if d.release != nil {
		d.release()
		d.release = nil
	}
	return nil
}

func (h *remote) reserve() bool {
	select {
	case h.slots <- struct{}{}:
		return true
	default:
		return false
	}
}
func (h *remote) release() { <-h.slots }

func (h *remote) Filelist(r *sftp.Request) (out sftp.ListerAt, err error) {
	list := r.Method == "List"
	if !list && r.Method != "Stat" && r.Method != "Lstat" {
		return nil, sftp.ErrSSHFxOpUnsupported
	}
	d := &listing{}
	if list {
		if !h.reserve() {
			return nil, sftp.ErrSSHFxFailure
		}
		d.release = h.release
		report := h.observe("浏览目录")
		defer func() {
			if err != nil {
				d.Close()
			}
			report(0, true, err)
		}()
	}
	if h.ctx.Err() != nil {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	if r.Filepath == "/" {
		if !list {
			d.items = []fs.FileInfo{entryInfo("/", nil, false)}
		} else {
			for _, name := range slices.Sorted(maps.Keys(h.shares)) {
				d.items = append(d.items, entryInfo(name, nil, h.mounts[h.shares[name]].writable))
			}
		}
		return d, nil
	}
	loc, e := h.locate(r.Filepath, false, false)
	if e != nil {
		return nil, e
	}
	if !list {
		d.items = []fs.FileInfo{entryInfo(path.Base(r.Filepath), loc.info, loc.writable)}
		return d, nil
	}
	if !loc.info.IsDir() {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	dir, e := loc.root.Open(loc.name)
	if e != nil {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	defer dir.Close()
	entries, e := dir.ReadDir(4097)
	if e != nil && !errors.Is(e, io.EOF) {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	if len(entries) > 4096 {
		return nil, TooLarge
	}
	for _, item := range entries {
		if h.ctx.Err() != nil {
			return nil, sftp.ErrSSHFxPermissionDenied
		}
		if !valid(item.Name()) {
			continue
		}
		fi, e := item.Info()
		if e == nil && !link(fi) && (fi.IsDir() || fi.Mode().IsRegular()) {
			d.items = append(d.items, entryInfo(item.Name(), fi, loc.writable))
		}
	}
	return d, nil
}

func (h *remote) Filecmd(r *sftp.Request) (err error) {
	label := map[string]string{"Mkdir": "新建目录", "Rmdir": "删除空目录", "Remove": "删除文件", "Rename": "重命名", "PosixRename": "重命名"}[r.Method]
	if label == "" {
		return sftp.ErrSSHFxOpUnsupported
	}
	report := h.observe(label)
	defer func() { report(0, true, err) }()
	h.mu.Lock()
	defer h.mu.Unlock()
	loc, e := h.locate(r.Filepath, true, r.Method == "Mkdir")
	if e != nil {
		return e
	}
	if r.Method == "Mkdir" {
		if loc.info != nil || loc.root.Mkdir(loc.name, 0700) != nil {
			return sftp.ErrSSHFxPermissionDenied
		}
		return nil
	}
	if !loc.info.IsDir() && !loc.singleFile() {
		return sftp.ErrSSHFxPermissionDenied
	}
	switch r.Method {
	case "Remove", "Rmdir":
		if loc.info.IsDir() != (r.Method == "Rmdir") || loc.root.Remove(loc.name) != nil {
			return sftp.ErrSSHFxPermissionDenied
		}
	case "Rename", "PosixRename":
		dst, e := h.locate(r.Target, true, true)
		if e != nil || dst.root != loc.root {
			return sftp.ErrSSHFxPermissionDenied
		}
		if dst.info != nil && (r.Method != "PosixRename" || !dst.singleFile() || loc.info.IsDir()) {
			return sftp.ErrSSHFxPermissionDenied
		}
		if loc.root.Rename(loc.name, dst.name) != nil {
			return sftp.ErrSSHFxPermissionDenied
		}
	}
	return nil
}
func (h *remote) PosixRename(r *sftp.Request) error { return h.Filecmd(r) }

func (loc location) singleFile() bool {
	f, e := regular(loc.root, loc.name, loc.info)
	if e != nil {
		return false
	}
	f.Close()
	return true
}
