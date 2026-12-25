// Package network selects one IPv4 interface. No wildcard listeners or port scans.
package network

import (
	"net"
	"net/netip"
)

func Local(ip netip.Addr) bool { return ip.Is4() && (ip.IsPrivate() || ip.IsLoopback()) }

func Addresses() []netip.Addr {
	var result []netip.Addr
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		as, _ := iface.Addrs()
		for _, a := range as {
			pr, e := netip.ParsePrefix(a.String())
			ip := pr.Addr()
			if e == nil && Local(ip) && !ip.IsLoopback() {
				result = append(result, ip)
			}
		}
	}
	return append(result, netip.MustParseAddr("127.0.0.1"))
}

// Determine the preferred outgoing interface without sending a datagram.
func Preferred() netip.Addr {
	c, e := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 9})
	if e == nil {
		defer c.Close()
		ip := c.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
		if Local(ip) {
			return ip
		}
	}
	return Addresses()[0]
}
