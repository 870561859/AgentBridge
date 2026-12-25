//go:build linux || darwin

package workspace

import (
	"os"
	"syscall"
)

func link(fi os.FileInfo) bool { return fi.Mode()&os.ModeSymlink != 0 }
func unique(f *os.File) bool {
	fi, e := f.Stat()
	return e == nil && fi.Sys().(*syscall.Stat_t).Nlink == 1
}
func canonical(string) error { return nil }

// The Windows disk view has no equivalent in the portable test harness.
func OpenDrives() *Set { return &Set{} }
