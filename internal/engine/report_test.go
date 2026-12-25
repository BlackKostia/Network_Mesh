package engine

import (
	"strings"
	"testing"

	"network-mesh/internal/config"
)

func TestReportHidesNames(t *testing.T) {
	s := State{
		Profiles: []ProfileState{{Profile: config.Profile{Name: "Acme Work", Alias: "acme", Hostname: "anna-pc", ControlURL: "https://hs.acme.example:8443"},
			User: "anna@acme.example", Tailnet: "acme.example", Peers: []Peer{{Name: "vault", DNS: "vault.tail1a2b.ts.net"}}}},
		VPNNames: map[string]string{"nm:1": "client-vpn"},
		Sites:    []config.Site{{Name: "Payroll", URL: "https://pay.acme.example/x", Host: "pay.acme.example"}},
	}
	in := `2026/12/25 21:15:03 Acme Work vault.tail1a2b.ts.net at 100.64.3.4 and fd7a:115c:a1e0::5 from 127.0.0.1:80
To authenticate, visit: https://login.tailscale.com/a/0a1b2c3d4e
key tskey-auth-kABC123-xyz nodekey:0123abcd user bob@old.example
open /home/anna/.config/x C:\Users\Anna\AppData client-vpn Payroll old-host.lan
tsnet starting with hostname "old-pc", dial tcp 203.0.113.7:443: connection refused`
	out := hide(s).Replace(in)
	for _, secret := range []string{"Acme", "acme", "vault", "tail1a2b", "100.64", "fd7a", "0a1b2c", "kABC", "0123abcd", "bob", "anna", "Anna", "client-vpn", "Payroll", "old-host", "old-pc", "203.0"} {
		if strings.Contains(out, secret) {
			t.Errorf("%q is still there:\n%s", secret, out)
		}
	}
	for _, keep := range []string{"2026/12/25 21:15:03", "127.0.0.1:80", "connection refused", "<network 1>"} {
		if !strings.Contains(out, keep) {
			t.Errorf("%q is gone:\n%s", keep, out)
		}
	}
}
