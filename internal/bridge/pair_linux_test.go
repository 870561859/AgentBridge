package bridge

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"agentbridge/internal/profile"
	"golang.org/x/crypto/ssh"
)

// Opt in to a real OpenSSH and systemd-creds loopback check. All state, including
// the simulated user's home and two project roots, is confined to test folders.
func TestProjectPairing(t *testing.T) {
	if os.Getenv("AGENTBRIDGE_TEST_PAIRING") != "1" {
		t.Skip("requires OpenSSH and systemd-creds --user")
	}
	opts := testOptions(t)
	share := filepath.Join(t.TempDir(), "项目 A")
	if err := os.Mkdir(share, 0700); err != nil {
		t.Fatal(err)
	}
	opts.Folders = []profile.Folder{{ID: "12345678", Path: share, Enabled: true, Writable: true}}
	srv, err := Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	addr := netip.MustParseAddrPort(srv.Address())
	pub := opts.Host.PublicKey()
	args := []string{"remember", addr.Addr().String(), strconv.Itoa(int(addr.Port())), base64.StdEncoding.EncodeToString(pub.Marshal()), ssh.FingerprintSHA256(pub)}
	home := t.TempDir()
	dir, other := t.TempDir(), t.TempDir()
	platform := "windows"
	notes := filepath.Join(dir, "AGENTS.md")
	original := []byte("# Existing project\r\nKeep these rules.\r\n")
	if err = os.WriteFile(notes, original, 0600); err != nil {
		t.Fatal(err)
	}
	scripts, err := filepath.Abs("../../skills/agentbridge-windows/scripts")
	if err != nil {
		t.Fatal(err)
	}
	callFrom := func(cwd, root string, ok bool, argv ...string) []byte {
		t.Helper()
		script := filepath.Join(scripts, "project.py")
		// Supply only the test server's random password through a private pipe.
		extra := []string{script}
		if argv[0] == "remember" {
			extra = []string{"-c", `import sys
sys.path.insert(0,sys.argv.pop(1))
import project
project.sys.stdin.isatty = lambda: True
project.getpass.getpass = lambda prompt: sys.stdin.read()
sys.exit(project.main())`, scripts}
		}
		extra = append(extra, "--project", root)
		if argv[0] == "remember" {
			extra = append(extra, "--platform", platform)
		}
		cmd := exec.CommandContext(t.Context(), "python3", append(extra, argv...)...)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "HOME="+home, "PYTHONDONTWRITEBYTECODE=1")
		if argv[0] == "remember" {
			cmd.Stdin = strings.NewReader(opts.Password)
		}
		out, err := cmd.CombinedOutput()
		if bytes.Contains(out, []byte(opts.Password)) {
			t.Fatal("secret appeared in output")
		}
		if (err == nil) != ok {
			t.Fatalf("%s: %v %s", argv[0], err, out)
		}
		return out
	}
	call := func(root string, ok bool, argv ...string) []byte {
		t.Helper()
		return callFrom(root, root, ok, argv...)
	}
	if !bytes.Contains(call(dir, true, args...), []byte("其他项目不可用")) {
		t.Fatal("missing project-only pairing message")
	}
	call(dir, true, args...)
	platform = "macos"
	call(dir, false, args...)
	platform = "windows"
	data, err := os.ReadFile(notes)
	if err != nil || !bytes.HasPrefix(data, original) || bytes.Count(data, []byte("## 本地开发机")) != 1 || bytes.Contains(data, []byte(opts.Password)) {
		t.Fatal("unsafe or duplicate instructions")
	}
	scope := []byte("**仅限当前项目。其他项目不得使用本配对，必须单独配对。**\r\n")
	if !bytes.Contains(data, scope) {
		t.Fatal("missing project-only scope in AGENTS.md")
	}
	if err = os.WriteFile(notes, bytes.Replace(data, scope, nil, 1), 0600); err != nil {
		t.Fatal(err)
	}
	call(dir, true, "status")
	call(dir, true, args...)
	if upgraded, err := os.ReadFile(notes); err != nil || !bytes.Equal(upgraded, data) {
		t.Fatal("previous pairing was not upgraded on explicit re-pair")
	}
	var info state
	if json.Unmarshal(call(dir, true, "status"), &info) != nil || info.Mode != "workspace" {
		t.Fatal("stored connection unavailable")
	}
	if !info.SFTP || !bytes.Contains(call(dir, true, "sftp", "ls", "/"), []byte("项目 A")) {
		t.Fatal("missing SFTP root")
	}
	dataFile := bytes.Repeat([]byte("hello-world"), 900000)
	if err = os.WriteFile(filepath.Join(dir, "in file"), dataFile, 0600); err != nil {
		t.Fatal(err)
	}
	call(dir, true, "sftp", "mkdir", "/项目 A/sub")
	call(dir, true, "sftp", "put", "in file", "/项目 A/sub/1 测试", "in file", "/项目 A/sub/2")
	call(dir, true, "sftp", "rename", "/项目 A/sub/1 测试", "/项目 A/sub/renamed")
	call(dir, true, "sftp", "get", "/项目 A/sub/renamed", "out file", "/项目 A/sub/2", "out2")
	for _, name := range []string{"out file", "out2"} {
		if actual, e := os.ReadFile(filepath.Join(dir, name)); e != nil || !bytes.Equal(actual, dataFile) {
			t.Fatal("OpenSSH SFTP roundtrip", e)
		}
	}
	call(dir, false, "sftp", "get", "/项目 A/sub/2", "out2")
	call(dir, false, "sftp", "ls", "/\n!true")
	call(dir, false, "sftp", "rm", "/项目 A/sub/*")
	call(dir, false, "sftp", "rm", "/项目 A/sub/missing")
	for _, name := range []string{"renamed", "2"} {
		call(dir, true, "sftp", "rm", "/项目 A/sub/"+name)
	}
	call(dir, true, "sftp", "rmdir", "/项目 A/sub")
	srv.SetSFTP(false)
	call(dir, false, "sftp", "ls", "/")
	call(other, false, "status")
	otherNotes := filepath.Join(other, "AGENTS.md")
	if err = os.WriteFile(otherNotes, data, 0600); err != nil {
		t.Fatal(err)
	}
	call(other, false, "status")
	call(other, false, "forget")
	for _, op := range []string{"status", "forget", "list disabled", "powershell"} {
		if !bytes.Contains(callFrom(other, dir, false, op), []byte("仅限当前项目")) {
			t.Fatalf("%s did not reject an unrelated working directory", op)
		}
	}
	callFrom(other, dir, false, args...)
	call(dir, true, "status")
	if copied, err := os.ReadFile(otherNotes); err != nil || !bytes.Equal(copied, data) {
		t.Fatal("unpaired project notes changed")
	}
	if err = os.Remove(otherNotes); err != nil {
		t.Fatal(err)
	}
	different := append([]string{}, args...)
	different[4] = "SHA256:invalid"
	call(dir, false, different...)
	call(dir, true, "status")
	sealed, _ := filepath.Glob(filepath.Join(home, ".local/share/agentbridge/projects/*.json"))
	if len(sealed) != 1 {
		t.Fatal("missing project credential")
	}
	stored, err := os.ReadFile(sealed[0])
	if err != nil || bytes.Contains(stored, []byte(opts.Password)) {
		t.Fatal("credential was not sealed")
	}
	call(dir, true, "forget")
	call(dir, false, "status")
	data, err = os.ReadFile(notes)
	if err != nil || !bytes.Equal(data, original) {
		t.Fatal("unrelated project rules changed")
	}
	platform = "macos"
	call(other, true, args...)
	if mac, err := os.ReadFile(otherNotes); err != nil || !bytes.Contains(mac, []byte("macOS 电脑")) {
		t.Fatal("missing Mac project label")
	}
	call(other, false, "zsh")
	call(other, false, "powershell")
	call(other, true, "status")
	call(other, true, "forget")
	if _, err = os.Stat(filepath.Join(other, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatal("new marker was not removed")
	}
	call(other, true, args...)
	current, err := os.ReadFile(otherNotes)
	if err != nil {
		t.Fatal(err)
	}
	manual := bytes.Replace(current, []byte("## 本地开发机"), []byte("## 本地开发机（手写备注）"), 1)
	if err = os.WriteFile(otherNotes, manual, 0600); err != nil {
		t.Fatal(err)
	}
	call(other, false, "status")
	call(other, false, args...)
	call(other, true, "forget")
	if kept, err := os.ReadFile(otherNotes); err != nil || !bytes.Equal(kept, manual) {
		t.Fatal("manual changes were lost")
	}
	if files, _ := filepath.Glob(filepath.Join(home, ".local/share/agentbridge/projects/*.json")); len(files) != 0 {
		t.Fatal("forgotten credentials remain on disk")
	}
}
