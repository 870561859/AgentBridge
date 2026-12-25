package profile

import (
	"bytes"
	"golang.org/x/crypto/ssh"
	"os"
	"path/filepath"
	"testing"
)

// Test only. Production uses DPAPI.
type testProtector struct{}

func (testProtector) Seal(in []byte) ([]byte, error) {
	b := bytes.Clone(in)
	for i := range b {
		b[i] ^= 0x56
	}
	return b, nil
}
func (p testProtector) Open(in []byte) ([]byte, error) { return p.Seal(in) }

func lifecycle(t *testing.T, p Protector) {
	home := t.TempDir()
	load := func() *Profile {
		v, err := Load(home, p)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := load()
	orig := v.Password()
	fp := ssh.FingerprintSHA256(v.Signer.PublicKey())
	if v.Fixed || orig != v.Password() || len(orig) != 24 {
		t.Fatal("temporary default")
	}
	s := v.Copy()
	s.Folders = []Folder{{"abcdefgh", home, true, false}}
	if err := v.Save(s); err != nil || v.Password() != orig {
		t.Fatal("edits rotated temporary password", err)
	}
	v = load()
	if v.Password() == orig || len(v.Folders) != 1 || v.Folders[0].Writable {
		t.Fatal("restart")
	}
	second := v.Password()
	s.Fixed = true
	if err := v.Save(s); err != nil {
		t.Fatal(err)
	}
	fixed := v.Password()
	v = load()
	if !v.Fixed || v.Password() != fixed || second == fixed {
		t.Fatal("fixed password not stable")
	}
	for _, name := range []string{"settings.json", "identity.bin"} {
		data, err := os.ReadFile(filepath.Join(home, name))
		if err != nil || bytes.Contains(data, []byte(orig)) || bytes.Contains(data, []byte(second)) || bytes.Contains(data, []byte(fixed)) || bytes.Contains(data, v.vault.Seed) {
			t.Fatal("cleartext credential", name)
		}
	}
	s.Fixed = false
	if err := v.Save(s); err != nil || v.Password() == second {
		t.Fatal("temporary password was reused", err)
	}
	s.Fixed = true
	if err := v.Save(s); err != nil || v.Password() != fixed {
		t.Fatal("switch lost fixed password", err)
	}
	if err := v.Reset(); err != nil {
		t.Fatal(err)
	}
	v = load()
	if v.Password() == fixed || fp != ssh.FingerprintSHA256(v.Signer.PublicKey()) {
		t.Fatal("reset changed identity or kept password")
	}
	if err := os.Remove(filepath.Join(home, "identity.bin")); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(home, p); err == nil {
		t.Fatal("missing identity must fail closed")
	}
}
func TestLifecycle(t *testing.T) { lifecycle(t, testProtector{}) }

func TestTrayNotificationsAndSFTPPersist(t *testing.T) {
	home := t.TempDir()
	load := func() *Profile {
		t.Helper()
		v, err := Load(home, testProtector{})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := load()
	if !v.SFTP || !v.TrayNotifications || !load().TrayNotifications {
		t.Fatal("new profiles must enable tray notifications")
	}
	// Existing installations have no TrayNotifications field.
	legacy := []byte(`{"Port":22222,"Fixed":true,"Address":"127.0.0.1","Folders":[]}`)
	if err := os.WriteFile(filepath.Join(home, "settings.json"), legacy, 0600); err != nil {
		t.Fatal(err)
	}
	v = load()
	if !v.TrayNotifications || !v.SFTP {
		t.Fatal("upgrading should preserve enabled notifications")
	}
	password := v.Password()
	for _, enabled := range []bool{false, true} {
		s := v.Copy()
		s.SFTP = enabled
		s.TrayNotifications = enabled
		if err := v.Save(s); err != nil {
			t.Fatal(err)
		}
		v = load()
		if v.SFTP != enabled || v.TrayNotifications != enabled || v.Port != 22222 || !v.Fixed || v.Address != "127.0.0.1" || v.Password() != password {
			t.Fatalf("incorrect settings after restart with notifications=%v", enabled)
		}
	}
}

func TestCustomPassword(t *testing.T) {
	v, err := Load(t.TempDir(), testProtector{})
	if err != nil {
		t.Fatal(err)
	}
	s := v.Copy()
	s.Fixed = true
	if err = v.Save(s); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "abc", "bad password with whitespace"} {
		if v.SetFixed(bad) == nil {
			t.Fatal("invalid custom password accepted")
		}
	}
	value := password() + password()
	if err = v.SetFixed(value); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(v.home, testProtector{})
	if err != nil || loaded.Password() != value {
		t.Fatal("custom password was not saved", err)
	}
}

func TestServiceHotkeysPersist(t *testing.T) {
	home := t.TempDir()
	load := func() *Profile {
		t.Helper()
		p, err := Load(home, testProtector{})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if load().ServiceHotkeys != (ServiceHotkeys{}) {
		t.Fatal("new profile registered shortcuts")
	}
	legacy := []byte(`{"Port":22222,"Fixed":true,"TrayNotifications":false}`)
	if err := os.WriteFile(filepath.Join(home, "settings.json"), legacy, 0600); err != nil {
		t.Fatal(err)
	}
	p := load()
	if p.ServiceHotkeys != (ServiceHotkeys{}) {
		t.Fatal("old profile should not claim global shortcuts")
	}
	password := p.Password()
	for _, keys := range []ServiceHotkeys{
		{Start: "Ctrl+Alt+S", Stop: "Ctrl+Alt+X", Toggle: "Ctrl+Shift+F9"},
		{Stop: "Alt+F8"}, {},
	} {
		s := p.Copy()
		s.ServiceHotkeys = keys
		if err := p.Save(s); err != nil {
			t.Fatal(err)
		}
		p = load()
		if p.ServiceHotkeys != keys || p.Port != 22222 || p.TrayNotifications || p.Password() != password {
			t.Fatal("shortcut change lost or modified unrelated settings")
		}
	}
}

func TestSkippedUpdatePersists(t *testing.T) {
	dir := t.TempDir()
	p, err := Load(dir, testProtector{})
	if err != nil || p.SkippedUpdate != "" {
		t.Fatal("default skip", err)
	}
	cfg := p.Copy()
	cfg.Fixed = true
	cfg.SFTP = false
	if err = p.Save(cfg); err != nil {
		t.Fatal(err)
	}
	pw := p.Password()
	cfg = p.Copy()
	cfg.SkippedUpdate = "v1.1.2"
	if err = p.Save(cfg); err != nil {
		t.Fatal(err)
	}
	p, err = Load(dir, testProtector{})
	if err != nil || p.SkippedUpdate != cfg.SkippedUpdate || p.Password() != pw || p.SFTP {
		t.Fatal("reload lost skip or changed existing preferences", err)
	}
}

func TestControlModePersistence(t *testing.T) {
	dir := t.TempDir()
	load := func() *Profile {
		t.Helper()
		p, err := Load(dir, testProtector{})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if load().FullControl {
		t.Fatal("new profile granted full control")
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"Port":2222,"Fixed":true,"SFTP":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	p := load()
	if p.FullControl {
		t.Fatal("legacy profile granted full control")
	}
	password := p.Password()
	for _, full := range []bool{true, false} {
		cfg := p.Copy()
		cfg.FullControl = full
		if err := p.Save(cfg); err != nil {
			t.Fatal(err)
		}
		p = load()
		if p.FullControl != full || p.Password() != password || p.SFTP {
			t.Fatal("preferences changed unexpectedly")
		}
	}
}
