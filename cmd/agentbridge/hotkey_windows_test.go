package main

import (
	"encoding/json"
	"net"
	"net/netip"
	"runtime"
	"slices"
	"testing"
	"time"
	"unsafe"

	"agentbridge/internal/profile"
	"golang.org/x/crypto/ssh"
)

// No keyboard input is generated. Register real shortcuts on a hidden test
// window and deliver WM_HOTKEY directly to the handler for this loopback app.
func TestServiceHotkeys(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dir := t.TempDir()
	load := func() *profile.Profile {
		t.Helper()
		p, err := profile.Load(dir, profile.DPAPI{})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := load()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p.Port = listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	h := ui("CreateWindowExW", 0, uintptr(unsafe.Pointer(u("STATIC"))), 0, 0, 0, 0, 1, 1, 0, 0, 0, 0)
	if h == 0 {
		t.Fatal("hidden test window unavailable")
	}
	defer ui("DestroyWindow", h)
	original := sendTrayData
	defer func() { sendTrayData = original; a = app{} }()
	sendTrayData = func(uintptr, *notifyData) bool { return true }
	a = app{hwnd: h, profile: p, inTray: true, ip: netip.MustParseAddr("127.0.0.1")}
	defer a.stop()
	defer a.releaseHotkeys()
	a.restoreHotkeys()
	if a.hotkeys.active != ([hotkeyCount]hotkey{}) {
		t.Fatal("unexpected defaults")
	}
	var keys []hotkey
	for _, vk := range "SXTQWERTYUIOPDFGHJKL0123456789" {
		k := hotkey{modCtrl | modAlt | modShift, uintptr(vk)}
		if a.registerKey(k) {
			a.unregisterKey(k)
			keys = append(keys, k)
			if len(keys) == 4 {
				break
			}
		}
	}
	if len(keys) != 4 {
		t.Fatal("need four unused test shortcuts")
	}
	for i, k := range keys[:3] {
		if err := a.setHotkey(i, k); err != nil {
			t.Fatal(err)
		}
	}
	saved := a.profile.ServiceHotkeys
	if err := a.setHotkey(stopService, keys[0]); err == nil {
		t.Fatal("duplicate accepted")
	}
	busy := keys[3]
	if ui("RegisterHotKey", h, 0x4100, busy.mods|noRepeat, busy.key) == 0 {
		t.Fatal("failed to simulate conflict")
	}
	err = a.setHotkey(startService, busy)
	ui("UnregisterHotKey", h, 0x4100)
	if err == nil || load().ServiceHotkeys != saved || a.hotkeys.active[startService] != keys[0] {
		t.Fatal("conflict must preserve previous shortcut")
	}
	a.releaseHotkeys()
	a.profile = load()
	a.restoreHotkeys()
	for i, k := range keys[:3] {
		if a.hotkeys.active[i] != k {
			t.Fatal("shortcut missing after restart")
		}
	}
	press := func(k hotkey) { wnd(h, 0x0312, k.id(), k.key<<16|k.mods) }
	a.hotkeys.open, a.hotkeys.recording = true, stopService+1
	press(keys[0])
	if a.server != nil || !a.hotkeys.warning || a.profile.ServiceHotkeys != saved {
		t.Fatal("editing triggered a service action")
	}
	a.closeHotkeySettings()
	a.updates.available.Tag = "v1.1.2"
	a.updates.pending = true
	press(keys[0])
	if a.updates.pending || a.updates.dialog || a.updates.label() == "" {
		t.Fatal("starting from tray should keep only the update header")
	}
	running := a.server
	if running == nil || !a.inTray || a.full {
		t.Fatal("start shortcut failed in tray")
	}
	press(keys[0])
	if a.server != running {
		t.Fatal("repeated start interrupted the service")
	}
	if err := a.setHotkey(startService, busy); err != nil || a.server != running {
		t.Fatal("rebinding interrupted service", err)
	}
	press(keys[1])
	press(keys[1])
	press(keys[0])
	if a.server != nil {
		t.Fatal("old binding still active or stop started service")
	}
	press(keys[2])
	if a.server == nil {
		t.Fatal("toggle did not start")
	}
	press(keys[2])
	if a.server != nil {
		t.Fatal("toggle did not stop")
	}
	// Exercise both the dedicated pair and the toggle after the user selected
	// full control. Check the actual SSH permissions, not just the UI flag.
	a.full = true
	a.updates.dialog = true
	press(busy)
	if a.updates.dialog || a.updates.label() == "" {
		t.Fatal("start hotkey did not dismiss reminder")
	}
	checkServiceMode(t, "full")
	press(keys[1])
	press(keys[1])
	if a.server != nil || !a.full {
		t.Fatal("stop hotkey cleared the selected control mode")
	}
	press(busy)
	checkServiceMode(t, "full")
	press(keys[2])
	if a.server != nil || !a.full {
		t.Fatal("toggle hotkey cleared the selected control mode")
	}
	press(keys[2])
	checkServiceMode(t, "full")
	a.toggle() // Stopping from the window still revokes full control.
	if a.server != nil || a.full {
		t.Fatal("explicit stop did not reset mode")
	}
	press(keys[2])
	checkServiceMode(t, "workspace")
	press(keys[1])
	if a.server != nil || a.full {
		t.Fatal("hotkey changed workspace mode")
	}
	if err := a.setHotkey(startService, hotkey{}); err != nil {
		t.Fatal(err)
	}
	press(busy)
	if a.server != nil || load().ServiceHotkeys.Start != "" {
		t.Fatal("clear did not persist")
	}
	a.releaseHotkeys()
	if !a.registerKey(keys[1]) {
		t.Fatal("shortcut still reserved after release")
	}
	a.unregisterKey(keys[1])
}

func checkServiceMode(t *testing.T, want string) {
	t.Helper()
	if a.server == nil {
		t.Fatal("service did not start")
	}
	client, err := ssh.Dial("tcp", a.server.Address(), &ssh.ClientConfig{
		User: "agent", Auth: []ssh.AuthMethod{ssh.Password(a.profile.Password())},
		HostKeyCallback: ssh.FixedHostKey(a.profile.Signer.PublicKey()), Timeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	data, err := session.Output("status")
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Mode     string
		Commands []string
	}
	if err = json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	if state.Mode != want || slices.Contains(state.Commands, "powershell") != (want == "full") {
		t.Fatalf("expected %s, got %+v", want, state)
	}
}
