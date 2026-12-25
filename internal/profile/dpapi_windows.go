package profile

import (
	"bytes"
	"golang.org/x/sys/windows"
	"unsafe"
)

type DPAPI struct{}

func (DPAPI) Seal(in []byte) ([]byte, error) { return protect(in, true) }
func (DPAPI) Open(in []byte) ([]byte, error) { return protect(in, false) }

func protect(in []byte, seal bool) ([]byte, error) {
	src := windows.DataBlob{Size: uint32(len(in)), Data: unsafe.SliceData(in)}
	var dst windows.DataBlob
	var err error
	if seal {
		err = windows.CryptProtectData(&src, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &dst)
	} else {
		err = windows.CryptUnprotectData(&src, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &dst)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(dst.Data)))
	b := unsafe.Slice(dst.Data, dst.Size)
	defer clear(b)
	return bytes.Clone(b), nil
}
