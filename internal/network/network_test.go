package network

import (
	"net/netip"
	"testing"
)

func TestLocal(t *testing.T) {
	for _, ip := range []string{"10.0.0.1", "192.168.1.10", "172.31.255.255", "127.0.0.1"} {
		if !Local(netip.MustParseAddr(ip)) {
			t.Error(ip)
		}
	}
	for _, ip := range []string{"0.0.0.0", "::", "::1", "169.254.1.2", "100.64.0.1", "203.0.113.4", "172.32.0.1"} {
		if Local(netip.MustParseAddr(ip)) {
			t.Error(ip)
		}
	}
}
