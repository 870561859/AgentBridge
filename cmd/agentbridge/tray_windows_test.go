package main

import (
	"runtime"
	"testing"
	"time"
	"unsafe"

	"agentbridge/internal/bridge"
	"agentbridge/internal/profile"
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
	p, err := profile.Load(t.TempDir(), profile.DPAPI{})
	if err != nil {
		t.Fatal(err)
	}
	testApp := app{profile: p}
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
	testApp.profile.FullControl = true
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

	testApp.inTray = true
	testApp.logging = true
	srv, password := testApp.server, testApp.profile.Password()
	changeNotifications := func(enabled bool) {
		t.Helper()
		if err := testApp.setTrayNotifications(enabled); err != nil {
			t.Fatal(err)
		}
		if testApp.canNotify() != enabled || testApp.server != srv || !testApp.profile.FullControl || !testApp.logging || testApp.profile.Password() != password {
			t.Fatal("notification preference affected unrelated state")
		}
	}
	testApp.updateIndicator(bridge.Connected)
	testApp.updateIndicator(bridge.Disconnected)
	if !testApp.balloon || !testApp.indicator.notifyOnDisconnect {
		t.Fatal("expected a balloon and a pending disconnect")
	}
	changeNotifications(false)
	last = sent[len(sent)-1]
	if testApp.balloon || last.Flags != nifInfo || last.Info[0] != 0 {
		t.Fatal("disabling notifications did not withdraw the balloon")
	}
	sent = nil
	changeNotifications(true)
	testApp.indicator.disconnectAt = time.Now().Add(-time.Second)
	testApp.updateIndicator(0)
	if len(sent) != 0 {
		t.Fatal("replayed a disconnect after toggling notifications")
	}
	changeNotifications(false)
	testApp.updateIndicator(bridge.Connected)
	testApp.updateIndicator(bridge.Activity)
	if testApp.frame != trayLeft || testApp.indicator.sessions != 1 {
		t.Fatal("muting notifications must preserve activity")
	}
	testApp.updateIndicator(bridge.Disconnected)
	testApp.indicator.pulseEnd = time.Time{}
	testApp.indicator.disconnectAt = time.Now().Add(-time.Second)
	testApp.updateIndicator(0)
	testApp.notify(bridge.Disconnected)
	for _, event := range sent {
		if event.Flags&nifInfo != 0 {
			t.Fatal("muted notifications reached Windows")
		}
	}
	changeNotifications(true)
	testApp.updateIndicator(bridge.Connected)
	if !testApp.balloon || windows.UTF16ToString(sent[len(sent)-1].Title[:]) != "助手已连接" {
		t.Fatal("notifications were not restored")
	}
}
