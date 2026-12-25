package workspace

import (
	"golang.org/x/sys/windows"
	"os"
	"strings"
	"syscall"
)

func link(fi os.FileInfo) bool {
	d, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	return !ok || d.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
func unique(f *os.File) bool {
	var d windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &d) == nil && d.NumberOfLinks == 1
}
func canonical(path string) error {
	f, e := os.Open(path)
	if e != nil {
		return Denied
	}
	defer f.Close()
	b := make([]uint16, 32768)
	n, e := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &b[0], uint32(len(b)), 0)
	if e != nil || n >= uint32(len(b)) || !strings.EqualFold(strings.TrimPrefix(windows.UTF16ToString(b[:n]), `\\?\`), path) {
		return Denied
	}
	return nil
}
