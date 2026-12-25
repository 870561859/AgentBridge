package workspace

import (
	"golang.org/x/sys/windows"
	"os"
)

// OpenDrives is only used by the explicitly selected Windows full-control mode.
// Never use network drives, UNC roots, optical drives, or the process cwd.
func OpenDrives() *Set {
	s := &Set{mounts: map[string]mount{}, shares: map[string]string{}}
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return s
	}
	for drive := 'A'; drive <= 'Z'; drive++ {
		if mask&(1<<(drive-'A')) == 0 {
			continue
		}
		name := string(drive)
		dir := name + ":\\"
		ptr, _ := windows.UTF16PtrFromString(dir)
		switch windows.GetDriveType(ptr) {
		case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE:
			if root, err := os.OpenRoot(dir); err == nil {
				s.mounts[name] = mount{root, true}
				s.share(name, name)
			}
		}
	}
	return s
}
