package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbridge/internal/bridge"
)

// Exercise an actual running EXE in a temporary directory, never the user's
// copy. The replacement only acknowledges startup; it does not create a UI.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "--update-ready" {
		exe, err := os.Executable()
		if err != nil || os.Getenv("AB_TEST_SWAP") != "1" || !signalUpdated(exe, os.Args[2]) {
			os.Exit(1)
		}
		time.Sleep(800 * time.Millisecond)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestWindowsInstall(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("AB_TEST_SWAP") == "1" && filepath.Base(exe) == "测试升级.exe" {
		broken := errors.New("simulate failed startup")
		err = installImage(exe, []byte("test"), func(string, string) error { return broken })
		if !errors.Is(err, broken) || !strings.Contains(err.Error(), "已恢复") {
			t.Fatalf("rollback: %v", err)
		}
		if b, err := os.ReadFile(exe); err != nil || !bytes.Equal(b, original) {
			t.Fatal("original not restored")
		}
		if err = installImage(exe, append(original, 42), launchAndWait); err != nil {
			t.Fatal(err)
		}
		return
	}
	dir := t.TempDir()
	copyPath := filepath.Join(dir, "测试升级.exe")
	if err = os.WriteFile(copyPath, original, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(copyPath, "-test.run=^TestWindowsInstall$")
	cmd.Env = append(os.Environ(), "AB_TEST_SWAP=1")
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("swap failed: %v %s", err, data)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		files, err := os.ReadDir(dir)
		if err == nil && len(files) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("backup cleanup: %v %v", files, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if b, err := os.ReadFile(copyPath); err != nil || !bytes.Equal(b, append(original, 42)) {
		t.Fatal("replacement not installed")
	}
	time.Sleep(time.Second) // allow the child to exit and release the file
}

func TestUpdateWhileServing(t *testing.T) {
	for _, state := range []*app{{server: &bridge.Server{}}, {check: &firewallCheck{}}} {
		state.updates.image = []byte("pending")
		state.installUpdate()
		if state.updates.installing || state.installed != nil || state.updates.label() != "安装更新并重启" {
			t.Fatal("must not update while service or firewall check is active")
		}
	}
}
