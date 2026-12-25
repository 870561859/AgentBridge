package bridge

import (
	"bytes"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestSFTPFullLocalDrive(t *testing.T) {
	o := testOptions(t)
	o.Run = PowerShell
	s := startTestServer(t, o)
	_, c := testSFTP(t, s)
	local := filepath.Join(t.TempDir(), "测试 sample.txt")
	p := "/" + strings.ToUpper(local[:1]) + filepath.ToSlash(local[2:])
	if _, err := c.Stat(p[:2]); err != nil {
		t.Fatal(err)
	}
	f, err := c.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write([]byte("sample")); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if data, e := os.ReadFile(local); e != nil || string(data) != "sample" {
		t.Fatal(e)
	}
	if err = c.Remove(p); err != nil {
		t.Fatal(err)
	}
}

// Optional interoperability check with Git for Windows' OpenSSH tools. A
// throwaway loopback server has access only to this test's temporary share.
func TestSFTPWindowsOpenSSH(t *testing.T) {
	if os.Getenv("AGENTBRIDGE_TEST_SFTP") != "1" {
		t.Skip("requires Git for Windows OpenSSH")
	}
	binary, err := exec.LookPath("sftp.exe")
	if err != nil {
		t.Fatal(err)
	}
	o := testShares(t)
	s := startTestServer(t, o)
	addr := netip.MustParseAddrPort(s.Address())
	base := t.TempDir()
	key := fmt.Sprintf("[%s]:%d %s", addr.Addr(), addr.Port(), ssh.MarshalAuthorizedKey(o.Host.PublicKey()))
	content := bytes.Repeat([]byte("test-openSSH"), 850000)
	for name, data := range map[string][]byte{
		"hosts":     []byte(key),
		"ask.sh":    []byte("#!/bin/sh\nprintf '%s\\n' \"$TEST_ONLY_PASSWORD\"\n"),
		"input.bin": content,
	} {
		if err = os.WriteFile(filepath.Join(base, name), data, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Use the SSH binary next to sftp, so MSYS paths and askpass agree.
	cmd := exec.CommandContext(t.Context(), binary,
		"-S", filepath.ToSlash(filepath.Join(filepath.Dir(binary), "ssh.exe")),
		"-F", "none", "-o", "BatchMode=no", "-o", "StrictHostKeyChecking=yes",
		"-o", "UserKnownHostsFile=hosts", "-o", "GlobalKnownHostsFile=none",
		"-o", "PreferredAuthentications=password", "-o", "NumberOfPasswordPrompts=1",
		"-P", fmt.Sprint(addr.Port()), "-b", "-", "agent@127.0.0.1")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Dir = base
	cmd.Env = append(os.Environ(), "SSH_ASKPASS=./ask.sh", "SSH_ASKPASS_REQUIRE=force", "DISPLAY=:0", "TEST_ONLY_PASSWORD="+o.Password)
	cmd.Stdin = strings.NewReader(`ls /
cd "/项目 A"
put input.bin "sample 文件"
get "sample 文件" output.bin
rm "sample 文件"
`)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("OpenSSH %v: %s", err, out)
	}
	if dst, e := os.ReadFile(filepath.Join(base, "output.bin")); e != nil || !bytes.Equal(dst, content) {
		t.Fatal("OpenSSH transfer mismatch", e)
	}
}
