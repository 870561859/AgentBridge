package firewall

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

const testApp = `C:\用户\桌面应用\Agent Bridge.exe`

func TestScopeAndRevoke(t *testing.T) {
	endpoint := netip.MustParseAddrPort("192.168.22.12:2222")
	r, ok := New(testApp, endpoint)
	if !ok {
		t.Fatal("valid endpoint")
	}
	for _, state := range []Status{Private, Domain} {
		args := r.arguments(state, false)
		want := []string{"advfirewall", "firewall", "add", "rule", "name=" + r.name, "dir=in", "program=" + testApp,
			"protocol=TCP", "action=allow", "profile=" + string(state), "localip=192.168.22.12", "localport=2222", "remoteip=LocalSubnet", "edge=no", "enable=yes"}
		if !slices.Equal(args, want) {
			t.Fatalf("unexpected scope %v", args)
		}
	}
	for _, status := range []Status{Unknown, Off, Covered, Restricted, Public, "any", "allprofiles"} {
		if r.arguments(status, false) != nil {
			t.Fatalf("must not add for %q", status)
		}
	}
	revoke, ok := New(testApp, netip.AddrPort{})
	if !ok || revoke.name != r.name || revoke.arguments(Private, false) != nil {
		t.Fatal("revocation must not grant access")
	}
	if !slices.Equal(revoke.arguments(Unknown, true), []string{"advfirewall", "firewall", "delete", "rule", "name=" + r.name, "dir=in", "program=" + testApp, "protocol=TCP"}) {
		t.Fatal("removal scope")
	}
	other, _ := New(`C:\Other\AgentBridge.exe`, endpoint)
	if other.name == r.name {
		t.Fatal("multiple installations must not affect one another")
	}
	if r2, _ := New(strings.ToUpper(testApp), endpoint); r2.name != r.name {
		t.Fatal("path case")
	}
}

func TestRejectInvalidScope(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:2222", "0.0.0.0:2222", "8.8.8.8:2222", "[::1]:2222", "10.0.0.5:80"} {
		if _, ok := New(testApp, netip.MustParseAddrPort(addr)); ok {
			t.Fatal(addr)
		}
	}
	for _, path := range []string{"", "relative.exe", `\\host\share\agent.exe`, `C:\%TEMP%\Agent.exe`, `C:\x" profile=any .exe`} {
		if _, ok := New(path, netip.MustParseAddrPort("10.0.0.5:2222")); ok {
			t.Fatal(path)
		}
	}
}

func TestFirewallResponse(t *testing.T) {
	for _, bad := range []string{"Private", "private/2", "private/1\nextra", "domain/1\npublic/1", "any/1"} {
		if parseResult(bad) != (Result{}) {
			t.Fatal("invalid response accepted")
		}
	}
	if parseResult("domain/1\r\n") != (Result{Domain, true}) || parseResult("off/0") != (Result{Off, false}) {
		t.Fatal("probe response")
	}
}
