package main

import (
	"fmt"
	"net"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"agentbridge/internal/profile"
	"golang.org/x/sys/windows/registry"
)

// Exercise a disposable test key, never Windows startup settings.
func TestStartupEntry(t *testing.T) {
	entry := startupEntry{fmt.Sprintf("Software\\AgentBridgeTest-%d-%d", os.Getpid(), time.Now().UnixNano())}
	t.Cleanup(func() {
		if err := registry.DeleteKey(registry.CURRENT_USER, entry.key); err != nil && err != registry.ErrNotExist {
			t.Error(err)
		}
	})
	exe := "C:\\测试 目录\\AgentBridge.exe"
	check := func(want string) {
		t.Helper()
		if got, err := entry.command(); err != nil || got != want {
			t.Fatalf("entry %q, want %q, err %v", got, want, err)
		}
	}
	check("")
	if err := entry.change(exe, "", func(string) bool { return false }); err != nil {
		t.Fatal(err)
	}
	check("")
	approve := func(string) bool { return true }
	if err := entry.change(exe, "", approve); err != nil {
		t.Fatal(err)
	}
	check("\"" + exe + "\" --login-workspace")
	if err := entry.change(exe, "", approve); err == nil {
		t.Fatal("overwrote concurrent change")
	}
	moved := "D:\\AgentBridge.exe"
	if err := entry.change(moved, loginCommand(exe), approve); err != nil {
		t.Fatal(err)
	}
	check(loginCommand(moved))
	if err := entry.change(moved, loginCommand(moved), nil); err != nil {
		t.Fatal(err)
	}
	check("")
}

func TestLoginWorkspace(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h := ui("CreateWindowExW", 0, uintptr(unsafe.Pointer(u("STATIC"))), 0, 0, 0, 0, 1, 1, 0, 0, 0, 0)
	if h == 0 {
		t.Fatal("hidden window unavailable")
	}
	defer ui("DestroyWindow", h)
	p, err := profile.Load(t.TempDir(), profile.DPAPI{})
	if err != nil {
		t.Fatal(err)
	}
	original := sendTrayData
	defer func() { sendTrayData = original; a = app{} }()
	sendTrayData = func(uintptr, *notifyData) bool { return true }
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	p.Port = ln.Addr().(*net.TCPAddr).Port
	p.FullControl = true
	a = app{hwnd: h, profile: p, inTray: true, trayReady: true}
	defer a.stop()
	if !a.fullControl() {
		t.Fatal("manual launch lost saved choice")
	}
	p.Address = "192.0.2.1"
	a.loginStart()
	if !a.waiting || a.server != nil || a.fullControl() {
		t.Fatal("selected address not ready")
	}
	a.toggle()
	p.Address = "127.0.0.1"
	a.tryLogin()
	if a.waiting || a.server != nil {
		t.Fatal("cancelled timer started service")
	}
	a.loginStart()
	if a.waiting || a.server != nil || a.notice == "" {
		t.Fatal("port conflict not reported")
	}
	ln.Close()
	a.loginStart()
	checkServiceMode(t, "workspace")
	if !a.profile.FullControl || a.fullControl() || a.waiting || a.frame != trayRunning {
		t.Fatal("unexpected effective or saved mode")
	}
	a.control(true, func(string) bool { return false })
	checkServiceMode(t, "workspace")
	a.toggle()
	a.tryLogin()
	if a.server != nil {
		t.Fatal("manual stop was undone")
	}
	a.toggle()
	checkServiceMode(t, "workspace")
	srv := a.server
	a.control(false, nil)
	if a.profile.FullControl || a.server != srv {
		t.Fatal("saving workspace preference disrupted service")
	}
	a.control(true, func(string) bool { return true })
	checkServiceMode(t, "full")
}
