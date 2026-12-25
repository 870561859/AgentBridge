// Package firewall describes a Windows inbound exception for this executable.
// No operation changes the firewall service, profile defaults or user policies.
package firewall

import (
	"crypto/sha256"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

type Status string

const (
	Unknown    Status = ""
	Off        Status = "off"
	Covered    Status = "covered"
	Restricted Status = "restricted"
	Public     Status = "public"
	Private    Status = "private"
	Domain     Status = "domain"
)

type Result struct {
	Status   Status
	HasRules bool
}

type Rule struct {
	program  string
	endpoint netip.AddrPort
	name     string
}

func New(program string, endpoint netip.AddrPort) (Rule, bool) {
	ip := endpoint.Addr()
	// The zero endpoint is only for finding and revoking previous rules.
	if (endpoint != (netip.AddrPort{}) && (!ip.Is4() || !ip.IsPrivate() || endpoint.Port() < 1024)) ||
		len(program) < 7 || program[1:3] != ":\\" || strings.ContainsAny(program, "\x00\r\n\"%*?") || !strings.HasSuffix(strings.ToLower(program), ".exe") {
		return Rule{}, false
	}
	key := sha256.Sum256([]byte(strings.ToLower(program)))
	return Rule{program, endpoint, fmt.Sprintf("AgentBridge-LAN-%x", key[:8])}, true
}

// Only the two trusted network categories can produce an add command.
// A shared, path-specific name allows cleanup even after the PC changes IP.
func (r Rule) arguments(status Status, remove bool) []string {
	if r.name == "" {
		return nil
	}
	action := "add"
	if remove {
		action = "delete"
	} else if !r.endpoint.IsValid() || (status != Private && status != Domain) {
		return nil
	}
	args := []string{"advfirewall", "firewall", action, "rule", "name=" + r.name,
		"dir=in", "program=" + r.program, "protocol=TCP"}
	if remove {
		return args
	}
	return append(args, "action=allow", "profile="+string(status), "localip="+r.endpoint.Addr().String(),
		"localport="+strconv.Itoa(int(r.endpoint.Port())), "remoteip=LocalSubnet", "edge=no", "enable=yes")
}

func parseResult(text string) Result {
	state, flag, ok := strings.Cut(strings.TrimSpace(text), "/")
	if !ok || (flag != "0" && flag != "1") {
		return Result{}
	}
	switch Status(state) {
	case Off, Covered, Restricted, Public, Private, Domain:
		return Result{Status(state), flag == "1"}
	}
	return Result{}
}
