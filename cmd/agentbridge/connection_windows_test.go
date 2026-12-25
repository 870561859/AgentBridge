package main

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"agentbridge/internal/profile"
	"golang.org/x/crypto/ssh"
)

func TestProjectInvitation(t *testing.T) {
	p, err := profile.Load(t.TempDir(), profile.DPAPI{})
	if err != nil {
		t.Fatal(err)
	}
	testApp := app{profile: p, ip: netip.MustParseAddr("192.0.2.18")}
	checkOnce := func(mode copyMode) {
		t.Helper()
		card := testApp.connection(mode, false)
		if !strings.Contains(card, testApp.passwordLabel()+" "+p.Password()) || strings.Contains(card, "AGENTS.md") ||
			!strings.HasPrefix(card, "仅本次使用，不保存") || strings.Contains(card, "请在当前项目里记住它") {
			t.Fatal("single-use copy must not ask to store a credential")
		}
		if strings.Contains(testApp.connection(mode, true), p.Password()) {
			t.Fatal("password in preview")
		}
	}
	for _, enabled := range []bool{true, false, true} {
		p.SFTP = enabled
		if strings.Contains(testApp.connection(useOnce, true), "SFTP") != enabled || strings.Contains(testApp.connection(rememberProject, true), "SFTP") != enabled {
			t.Fatal("card does not match SFTP setting")
		}
	}
	checkOnce(useOnce)
	preview := testApp.connection(rememberProject, true)
	if p.Fixed || !strings.Contains(preview, "固定密码 •") || strings.Contains(preview, p.Password()) || testApp.connection(rememberProject, false) != "" {
		t.Fatal("preview must not switch or expose a temporary password")
	}
	s := p.Copy()
	s.Fixed = true
	if err = p.Save(s); err != nil {
		t.Fatal(err)
	}
	checkOnce(useOnce)
	for _, mask := range []bool{false, true} {
		card := testApp.connection(rememberProject, mask)
		if !strings.HasPrefix(card, "我的本地开发机是") || strings.Contains(card, p.Password()) == mask {
			t.Fatal("unexpected masked/fixed card")
		}
		for _, word := range []string{"192.0.2.18:2222", "主机指纹 SHA256:", "主机公钥 ssh-ed25519", "status", "AGENTS.md", "保留其他内容", "不要复述密码", "仅限当前项目", "其他项目不得使用", "禁止写入全局配置"} {
			if !strings.Contains(card, word) {
				t.Fatalf("missing pairing instruction %q", word)
			}
		}
	}
	checkOnce(useOnce)
	if dir := os.Getenv("AGENTBRIDGE_TEST_PREVIEW"); dir != "" {
		for mode, name := range map[copyMode]string{useOnce: "once.txt", rememberProject: "project.txt"} {
			data := testApp.connection(mode, true)
			if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// A test-only profile, hidden window and loopback listener exercise the real
// restart path without using the user's clipboard, tray or app settings.
func TestCopySwitchesToFixed(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dir := t.TempDir()
	p, err := profile.Load(dir, profile.DPAPI{})
	if err != nil {
		t.Fatal(err)
	}
	h := ui("CreateWindowExW", 0, uintptr(unsafe.Pointer(u("STATIC"))), 0, 0, 0, 0, 1, 1, 0, 0, 0, 0)
	if h == 0 {
		t.Fatal("hidden window")
	}
	defer ui("DestroyWindow", h)
	original := sendTrayData
	defer func() { sendTrayData = original; a = app{} }()
	sendTrayData = func(uintptr, *notifyData) bool { return true }
	a = app{hwnd: h, profile: p, ip: netip.MustParseAddr("127.0.0.1")}
	if a.prepareConnection(rememberProject) != "" || p.Fixed {
		t.Fatal("stopped service changed settings")
	}
	a.listen(netip.AddrPortFrom(a.ip, 0))
	defer a.stop()
	p.Port = int(netip.MustParseAddrPort(a.server.Address()).Port())
	temp, old := p.Password(), a.server
	if a.prepareConnection(-1) != "" || !strings.Contains(a.prepareConnection(useOnce), temp) || p.Fixed || a.server != old {
		t.Fatal("cancel or default copy switched credentials")
	}
	var card string
	accept := func(s string) error {
		if a.copied != noCopy {
			t.Fatal("copy succeeded before clipboard accepted the card")
		}
		card = s
		return nil
	}
	if err := a.copyTo(useOnce, accept); err != nil || a.copied != useOnce || !strings.Contains(card, temp) || !strings.Contains(a.notice, "本次") {
		t.Fatal("missing single-use success feedback")
	}
	blocked := errors.New("clipboard busy")
	if a.copyTo(useOnce, func(string) error { return blocked }) != blocked || a.copied != noCopy || !strings.Contains(a.notice, "失败") {
		t.Fatal("failed clipboard write showed success")
	}
	if err := a.copyTo(rememberProject, accept); err != nil || a.copied != rememberProject || !strings.Contains(a.notice, "其他项目") {
		t.Fatal("missing project-only success feedback")
	}
	wnd(h, 0x0113, noticeTimer, 0)
	if a.copied != noCopy || a.notice != "" {
		t.Fatal("copy confirmation did not clear on timer")
	}
	if !p.Fixed || a.server == nil || a.server == old || strings.Contains(card, temp) || !strings.Contains(card, "固定密码 "+p.Password()) {
		t.Fatal("pairing did not restart with the fixed password")
	}
	current := a.server
	if a.prepareConnection(rememberProject) != card || a.server != current {
		t.Fatal("repeated pairing changed the credential or service")
	}
	reloaded, err := profile.Load(dir, profile.DPAPI{})
	if err != nil || !reloaded.Fixed || reloaded.Password() != p.Password() {
		t.Fatal("fixed selection not persisted")
	}
	client, err := ssh.Dial("tcp", current.Address(), &ssh.ClientConfig{
		User: "agent", Auth: []ssh.AuthMethod{ssh.Password(reloaded.Password())},
		HostKeyCallback: ssh.FixedHostKey(p.Signer.PublicKey()), Timeout: 3 * time.Second,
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
	if err := session.Run("status"); err != nil {
		t.Fatal(err)
	}
}
