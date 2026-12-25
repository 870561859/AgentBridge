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
	"agentbridge/internal/update"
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
			a = app{scale: dpi, focus: -1, server: &bridge.Server{}, ip: netip.MustParseAddr("192.0.2.18")}
			a.profile = &profile.Profile{Settings: profile.Settings{
				FullControl: true, Port: 2222, Fixed: true, TrayNotifications: true, SFTP: true,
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
			for _, pos := range []struct{ x, y int }{{572, 105}, {660, 112}, {810, 112}} {
				n := 0
				for _, b := range a.hits {
					if b.contains(px(pos.x)*96/dpi, px(pos.y)*96/dpi) {
						n++
						if pos.x == 660 && b.contains(810, 112) {
							t.Error("single-use and project copy buttons overlap")
						}
					}
				}
				if n != 1 {
					t.Errorf("expected one copy or preview button at %d, got %d", pos.x, n)
				}
			}
			defer func() {
				for _, font := range c.fonts {
					gd("DeleteObject", font)
				}
			}()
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
			save := func(name string) {
				dir := os.Getenv("AGENTBRIDGE_TEST_PREVIEW")
				if dir == "" {
					return
				}
				img := image.NewRGBA(image.Rect(0, 0, w, h))
				for i, v := range pixels {
					img.SetRGBA(i%w, i/w, imgcolor.RGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255})
				}
				file, err := os.CreateTemp(dir, fmt.Sprintf("%s-%d-*.png", name, dpi))
				if err != nil {
					t.Fatal(err)
				}
				defer file.Close()
				if err = png.Encode(file, img); err != nil {
					t.Fatal(err)
				}
				t.Log(filepath.Base(file.Name()))
			}
			save("panel")
			a.updates.available.Tag = "v1.1.4"
			c.draw()
			gd("GdiFlush")
			matches := 0
			for _, b := range a.hits {
				if b.contains(376, 30) {
					matches++
				}
			}
			if matches != 1 {
				t.Errorf("update link targets: %d", matches)
			}
			if dpi == 120 {
				save("update")
			}
			a.updates.available = update.Release{Tag: "v1.1.4", Size: 8 << 20, Signed: true,
				Notes: [2]string{"改进文件传输时的进度显示", "优化高分辨率屏幕上的文字显示"}}
			server := a.server
			a.server, a.profile.FullControl, a.updates.dialog = nil, false, true
			c.draw()
			gd("GdiFlush")
			if len(a.hits) != 4 {
				t.Fatalf("background controls still active: %d", len(a.hits))
			}
			for _, target := range []point{{654, 165}, {300, 404}, {480, 404}, {613, 404}} {
				count := 0
				for _, hit := range a.hits {
					if hit.contains(px(int(target.X))*96/dpi, px(int(target.Y))*96/dpi) {
						count++
					}
					if hit.contains(810, 112) || hit.contains(800, 30) {
						t.Fatal("background action enabled")
					}
				}
				if count != 1 {
					t.Fatal("missing reminder action", target, count)
				}
			}
			save("reminder")
			a.server, a.profile.FullControl = server, true
			c.draw()
			if len(a.hits) != 4 {
				t.Fatal("missing download while running")
			}
			a.updates.job = &updateJob{download: true, speed: 1.2 * (1 << 20)}
			a.updates.job.received.Store(5452596)
			c.draw()
			gd("GdiFlush")
			save("progress")
			if len(a.hits) != 3 {
				t.Fatal("unexpected download actions")
			}
			a.updates.job = nil
			a.updates.image = []byte("verified")
			c.draw()
			if len(a.hits) != 3 {
				t.Fatal("missing stop and install action")
			}
			a.updates = updateState{}
			for _, test := range []struct {
				mode        copyMode
				name        string
				fixed       bool
				left, right int
			}{
				{useOnce, "once", false, green, blue},
				{rememberProject, "paired", true, tint, green},
				{noCopy, "temporary", false, tint, blue},
			} {
				a.copied, a.profile.Fixed = test.mode, test.fixed
				a.notice = test.mode.confirmation()
				c.draw()
				gd("GdiFlush")
				for x, want := range map[int]int{625: test.left, 737: test.right} {
					if int(pixels[px(99)*w+px(x)]&0xffffff) != want {
						t.Errorf("%s: wrong button color at %d", test.name, x)
					}
				}
				if dpi == 120 || test.mode == rememberProject {
					save(test.name)
				}
			}
			a.profile.Fixed = true
			a.hotkeys.open = true
			a.hotkeys.active[0] = parseHotkey("Ctrl+Alt+S")
			a.hotkeys.active[1] = parseHotkey("Ctrl+Alt+X")
			a.profile.ServiceHotkeys = profile.ServiceHotkeys{Start: "Ctrl+Alt+S", Stop: "Ctrl+Alt+X"}
			c.draw()
			gd("GdiFlush")
			for _, y := range []int{220, 303, 386, 485} {
				x := 550
				if y == 485 {
					x = 755
				}
				n := 0
				for _, b := range a.hits {
					if b.contains(px(x)*96/dpi, px(y)*96/dpi) {
						n++
					}
				}
				if n != 1 {
					t.Errorf("expected one hotkey settings target at %d,%d", x, y)
				}
			}
			if dpi == 120 {
				save("hotkeys")
			}
		})
	}
}
