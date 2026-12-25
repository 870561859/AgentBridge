package workspace

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/pkg/sftp"
)

// Uploads are private staging files until the protocol sends CLOSE. A dropped
// channel calls TransferError before Close. The old destination survives both
// a failed write and a cancellation, regardless of the number of packets.
type transfer struct {
	mu      sync.Mutex
	owner   *remote
	loc     location
	file    *os.File
	tmp     string
	parent  *os.Root
	aborted bool
	bytes   int64
	report  func(int64, bool, error)
}

func (h *remote) Fileread(r *sftp.Request) (io.ReaderAt, error)           { return h.open(r, false) }
func (h *remote) Filewrite(r *sftp.Request) (io.WriterAt, error)          { return h.open(r, true) }
func (h *remote) OpenFile(r *sftp.Request) (sftp.WriterAtReaderAt, error) { return h.open(r, true) }

func (h *remote) open(r *sftp.Request, writing bool) (out *transfer, err error) {
	if !h.reserve() {
		return nil, sftp.ErrSSHFxFailure
	}
	action := "下载"
	if writing {
		action = "上传"
	}
	t := &transfer{owner: h, report: h.observe(action)}
	defer func() {
		if err != nil {
			if t.file != nil {
				t.file.Close()
			}
			if t.parent != nil {
				if t.tmp != "" {
					t.parent.Remove(t.tmp)
				}
				t.parent.Close()
			}
			h.release()
			t.report(0, true, err)
		}
	}()
	flags := r.Pflags()
	loc, e := h.locate(r.Filepath, writing, writing && flags.Creat)
	if e != nil {
		return nil, e
	}
	t.loc = loc
	if !writing {
		t.file, e = regular(loc.root, loc.name, loc.info)
		if e != nil {
			return nil, sftp.ErrSSHFxPermissionDenied
		}
		return t, nil
	}
	// pkg/sftp may dispatch pipelined writes in parallel. An append flag
	// discards packet offsets, so it cannot preserve the client's ordering.
	if flags.Append {
		return nil, sftp.ErrSSHFxOpUnsupported
	}
	if !flags.Write || flags.Excl && loc.info != nil {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	var old *os.File
	if loc.info != nil {
		old, e = regular(loc.root, loc.name, loc.info)
		if e != nil {
			return nil, sftp.ErrSSHFxPermissionDenied
		}
		defer old.Close()
	}
	// Pin the staging directory so cleanup still works if its path moves.
	t.parent, e = loc.root.OpenRoot(filepath.Dir(loc.name))
	if e != nil {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	tmp := ".agentbridge-" + ID() + ID()
	t.file, e = t.parent.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	t.tmp = tmp
	if old != nil && !flags.Trunc {
		// Random writes preserve the other bytes. Never buffer the whole file.
		buf := make([]byte, 128<<10)
		for {
			if h.ctx.Err() != nil {
				return nil, sftp.ErrSSHFxPermissionDenied
			}
			n, readErr := old.Read(buf)
			if n > 0 {
				if _, e = t.file.Write(buf[:n]); e != nil {
					return nil, sftp.ErrSSHFxFailure
				}
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				return nil, sftp.ErrSSHFxFailure
			}
		}
	}
	return t, nil
}

func (t *transfer) TransferError(error) {
	t.mu.Lock()
	t.aborted = true
	t.mu.Unlock()
}
func (t *transfer) ReadAt(p []byte, off int64) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.aborted || t.owner.ctx.Err() != nil {
		return 0, sftp.ErrSSHFxPermissionDenied
	}
	n, err := t.file.ReadAt(p, off)
	if err != nil && !errors.Is(err, io.EOF) {
		t.aborted = true
		return 0, sftp.ErrSSHFxFailure
	}
	t.bytes += int64(n)
	t.report(t.bytes, false, nil)
	return n, err
}
func (t *transfer) WriteAt(p []byte, off int64) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.tmp == "" || t.aborted || t.owner.ctx.Err() != nil {
		return 0, sftp.ErrSSHFxPermissionDenied
	}
	n, err := t.file.WriteAt(p, off)
	if err != nil || n != len(p) {
		t.aborted = true
		return n, sftp.ErrSSHFxFailure
	}
	t.bytes += int64(n)
	t.report(t.bytes, false, nil)
	return n, nil
}

func (t *transfer) Close() (err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	defer t.owner.release()
	defer func() { t.report(t.bytes, true, err) }()
	if t.tmp != "" {
		defer t.parent.Close()
		defer t.parent.Remove(t.tmp)
		if !t.aborted && t.owner.ctx.Err() == nil && t.file.Sync() != nil {
			t.aborted = true
		}
	}
	fi, statErr := t.file.Stat()
	if t.file.Close() != nil || t.aborted || t.owner.ctx.Err() != nil || statErr != nil {
		return sftp.ErrSSHFxFailure
	}
	if t.tmp == "" {
		return nil
	}
	h := t.owner
	h.mu.Lock()
	defer h.mu.Unlock()
	loc := t.loc
	staged, e := loc.root.Lstat(filepath.Join(filepath.Dir(loc.name), t.tmp))
	if e != nil || link(staged) || !os.SameFile(fi, staged) || h.ctx.Err() != nil {
		return sftp.ErrSSHFxPermissionDenied
	}
	current, e := inspect(loc.root, filepath.ToSlash(loc.name), true)
	if e != nil {
		return sftp.ErrSSHFxPermissionDenied
	}
	if loc.info == nil {
		if current != nil || t.parent.Link(t.tmp, filepath.Base(loc.name)) != nil {
			return Conflict
		}
	} else {
		if current == nil || !os.SameFile(current, loc.info) || current.Size() != loc.info.Size() || !current.ModTime().Equal(loc.info.ModTime()) || !loc.singleFile() {
			return Conflict
		}
		if t.parent.Rename(t.tmp, filepath.Base(loc.name)) != nil {
			return sftp.ErrSSHFxPermissionDenied
		}
	}
	return nil
}
