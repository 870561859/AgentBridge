package firewall

import (
	"context"
	"net/netip"
	"os"
	"reflect"
	"testing"
	"unsafe"

	"agentbridge/internal/network"
	"golang.org/x/sys/windows"
)

func TestWindowsFirewallParameters(t *testing.T) {
	if unsafe.Sizeof(shellExecuteInfo{}) != 112 {
		t.Fatal("unexpected x64 SHELLEXECUTEINFOW layout")
	}
	r, _ := New(testApp, netip.MustParseAddrPort("192.168.22.12:2222"))
	args := r.arguments(Private, false)
	got, err := windows.DecomposeCommandLine(windows.ComposeCommandLine(args))
	if err != nil || !reflect.DeepEqual(got, args) {
		t.Fatal("Windows command line", got, err)
	}
	// Invalid states are rejected before ShellExecuteExW.
	if r.Apply(1, Result{Status: Public}, false) == nil || r.Apply(1, Result{}, true) == nil {
		t.Fatal("public, unknown or absent rules must not request elevation")
	}
}

// Read-only integration test. It never creates a rule or asks for elevation.
func TestWindowsFirewallProbe(t *testing.T) {
	if os.Getenv("AGENTBRIDGE_TEST_FIREWALL") != "1" {
		t.Skip("set AGENTBRIDGE_TEST_FIREWALL=1 to query Windows Firewall on a connected host")
	}
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r, ok := New(path, netip.AddrPortFrom(network.Preferred(), 2222))
	if !ok {
		t.Fatal("a private IPv4 address and a local executable are required")
	}
	res := r.Check(context.Background())
	if res.Status == Unknown {
		t.Fatal("could not query firewall profile")
	}
	t.Log("network firewall state", res.Status)
}
