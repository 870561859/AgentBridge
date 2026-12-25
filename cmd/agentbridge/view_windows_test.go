package main

import (
	"fmt"
	"image"
	imgcolor "image/color"
	"image/png"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"unsafe"

	"agentbridge/internal/bridge"
	"agentbridge/internal/profile"
)

// Render only synthetic data into a private, top-down bitmap. This test never
// reads the desktop or the user's settings, and does not start an SSH server.
func TestPanelScaling(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer startSmoothing()()
	if !smoothing {
		t.Fatal("cannot start GDI+")
	}
	defer func() { a = app{} }()
	for _, dpi := range []int{96, 120, 144} {
		t.Run(fmt.Sprintf("%d", dpi), func(t *testing.T) {
			a = app{scale: dpi, focus: -1, full: true, server: &bridge.Server{}, ip: netip.MustParseAddr("192.0.2.18")}
			a.profile = &profile.Profile{Settings: profile.Settings{
				Port: 2222, Fixed: true, TrayNotifications: true,
				Folders: []profile.Folder{
					{Path: `D:\Code\后台服务`, Enabled: true, Writable: true},
					{Path: `D:\Code\frontend`, Enabled: true, Writable: false},
					{Path: `E:\Docs\接口文档`},
				},
			}}
			w, h := px(width), px(heightNow())
			dc := gd("CreateCompatibleDC", 0)
			defer gd("DeleteDC", dc)
			var bits unsafe.Pointer
			// BITMAPINFOHEADER with biPlanes=1, biBitCount=32 and BI_RGB.
			header := [10]int32{40, int32(w), -int32(h), 32<<16 | 1}
			bmp := gd("CreateDIBSection", dc, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
			if bmp == 0 || bits == nil {
				t.Fatal("cannot create bitmap")
			}
			defer gd("DeleteObject", bmp)
			old := gd("SelectObject", dc, bmp)
			defer gd("SelectObject", dc, old)
			c := canvas{dc: dc, fonts: map[int]uintptr{}}
			c.draw()
			for _, font := range c.fonts {
				gd("DeleteObject", font)
			}
			gd("GdiFlush")
			pixels := unsafe.Slice((*uint32)(bits), w*h)
			// Each switch has a distinct hit target and the expected on/off color.
			for _, check := range []struct{ x, col int }{{689, blue}, {882, gray}} {
				n := 0
				for _, b := range a.hits {
					if b.contains(px(check.x)*96/dpi, px(496)*96/dpi) {
						n++
					}
				}
				if n != 1 || int(pixels[px(496)*w+px(check.x)]&0xffffff) != check.col {
					t.Errorf("incorrect switch at %d", check.x)
				}
			}
			if dir := os.Getenv("AGENTBRIDGE_TEST_PREVIEW"); dir != "" {
				img := image.NewRGBA(image.Rect(0, 0, w, h))
				for i, v := range pixels {
					img.SetRGBA(i%w, i/w, imgcolor.RGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255})
				}
				file, err := os.CreateTemp(dir, fmt.Sprintf("panel-%d-*.png", dpi))
				if err != nil {
					t.Fatal(err)
				}
				defer file.Close()
				if err = png.Encode(file, img); err != nil {
					t.Fatal(err)
				}
				t.Log(filepath.Base(file.Name()))
			}
		})
	}
}
