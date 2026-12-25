package workspace

import (
	"agentbridge/internal/profile"
	"os"
	"path/filepath"
	"testing"
)

func TestBoundary(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	if !Overlap(dir, filepath.Join(dir, "sub")) || Overlap(dir, dir+"2") {
		t.Fatal("overlap")
	}
	if Check(dir, []string{filepath.Join(dir, "settings")}) == nil {
		t.Fatal("protected directory")
	}
	f := profile.Folder{Path: dir, ID: "testtest", Enabled: true, Writable: true}
	if _, e := Open([]profile.Folder{f, f}); e == nil {
		t.Fatal("overlap accepted")
	}
	w, e := Open([]profile.Folder{f})
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	target := filepath.Join(out, "secret")
	if e = os.WriteFile(target, []byte("test"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Link(target, filepath.Join(dir, "hard")); e != nil {
		t.Fatal(e)
	}
	if _, e = w.Do("read", "testtest/hard", "", nil); e == nil {
		t.Fatal("hard link read")
	}
	if e = os.Symlink(out, filepath.Join(dir, "escape")); e != nil {
		t.Skip(e)
	}
	if _, e = w.Do("read", "testtest/escape/secret", "", nil); e == nil {
		t.Fatal("link read")
	}
	if _, e = w.Do("write", "testtest/escape/new", "new", nil); e == nil {
		t.Fatal("link write")
	}
	if _, e = os.Stat(filepath.Join(out, "new")); !os.IsNotExist(e) {
		t.Fatal("link escaped")
	}
}
