package main

import (
	"runtime"
	"testing"
	"time"
	"unsafe"

	"agentbridge/internal/bridge"
	"golang.org/x/sys/windows"
)

// Exercise the real Windows resources, hidden window and timer calls. Capture
// Shell requests so a test run never shows a notification on the user's desktop.
func TestWindowsTray(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var instance windows.Handle
	if err := windows.GetModuleHandleEx(2, nil, &instance); err != nil {
		t.Fatal(err)
	}
	var testApp app
	testApp.loadTrayIcons(uintptr(instance))
	defer testApp.releaseTrayIcons()
	handles := make(map[uintptr]bool)
	for id, h := range testApp.trayIcons {
		if h == 0 || handles[h] {
			t.Fatalf("invalid icon resource %d", id+2)
		}
		handles[h] = true
	}
	if unsafe.Sizeof(notifyData{}) != 976 {
		t.Fatal("unexpected x64 NOTIFYICONDATAW layout")
	}
	h := ui("CreateWindowExW", 0, uintptr(unsafe.Pointer(u("STATIC"))), 0, 0, 0, 0, 1, 1, 0, 0, uintptr(instance), 0)
	if h == 0 {
		t.Fatal("hidden test window")
	}
	defer ui("DestroyWindow", h)
	testApp.hwnd = h
	original := sendTrayData
	defer func() { sendTrayData = original }()
	var sent []notifyData
	sendTrayData = func(action uintptr, d *notifyData) bool {
		if d.Hwnd != h || d.ID != 1 {
			t.Fatal("wrong notification target")
		}
		if action == 1 && (d.Flags&nifInfo) == 0 && d.Icon == 0 {
			t.Fatal("empty icon")
		}
		sent = append(sent, *d)
		return true
	}

	testApp.tray(0)
	if !testApp.trayReady || sent[0].Icon != testApp.trayIcons[trayStopped] {
		t.Fatal("stopped icon missing")
	}
	testApp.server = &bridge.Server{}
	testApp.updateIndicator(bridge.Connected)
	if len(sent) != 2 || sent[1].Icon != testApp.trayIcons[trayRunning] {
		t.Fatal("foreground login should only update icon")
	}
	testApp.updateIndicator(bridge.Disconnected)
	testApp.indicator.disconnectAt = time.Now().Add(-time.Second)
	testApp.updateIndicator(0)
	if len(sent) != 2 {
		t.Fatal("unexpected foreground notification")
	}

	testApp.inTray = true
	testApp.full = true
	testApp.updateIndicator(bridge.Connected)
	login := sent[len(sent)-1]
	if login.Flags != nifInfo|nifRealtime || windows.UTF16ToString(login.Title[:]) != "助手已连接" || windows.UTF16ToString(login.Info[:]) != "当前已开启完全控制。" {
		t.Fatal("missing full control notification")
	}
	testApp.updateIndicator(bridge.Activity)
	if sent[len(sent)-1].Icon != testApp.trayIcons[trayLeft] {
		t.Fatal("no animated icon")
	}
	testApp.updateIndicator(bridge.Disconnected)
	testApp.indicator.pulseEnd = time.Time{}
	testApp.indicator.disconnectAt = time.Now().Add(-time.Second)
	testApp.updateIndicator(0)
	if testApp.frame != trayRunning || windows.UTF16ToString(sent[len(sent)-1].Title[:]) != "助手已断开" {
		t.Fatal("end of activity")
	}
	testApp.restoring()
	last := sent[len(sent)-1]
	if testApp.inTray || testApp.balloon || last.Flags != nifInfo || last.Info[0] != 0 {
		t.Fatal("restore didn't cancel balloon")
	}
}
