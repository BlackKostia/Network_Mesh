package engine

import (
	"net/netip"
	"strings"
	"testing"

	"network-mesh/internal/netsetup"
)

func TestConflicts(t *testing.T) {
	r := func(iface, dst string) netsetup.SysRoute {
		return netsetup.SysRoute{Iface: iface, Dst: netip.MustParsePrefix(dst)}
	}
	routes := []netsetup.SysRoute{
		r("wlan0", "0.0.0.0/0"), r("wlan0", "192.168.1.0/24"), r("wlan0", "169.254.0.0/16"),
		r("tun0", "0.0.0.0/1"), r("tun0", "128.0.0.0/1"), r("tun0", "192.168.1.0/24"), r("tun0", "10.8.0.0/24"),
		r("wg0", "0.0.0.0/0"), r("wg0", "192.168.1.7/32"), r("wg0", "10.0.0.0/8"),
	}
	own := []Claim{{Side: "w", Net: "192.168.1.0/24"}, {Side: "h", Net: "192.168.0.0/16"}, {Side: "h", Net: "172.20.0.0/16"}}
	tunnel := func(s string) bool { return s != "wlan0" }
	winner := func(ip netip.Addr) string { return "tun0" }
	got := map[string]Conflict{}
	for _, c := range findConflicts(routes, own, tunnel, winner) {
		got[c.Kind+" "+c.Net+" "+c.A.Side+">"+c.B.Side] = c
	}
	for _, want := range []string{
		"system 192.168.1.0/24 if:tun0>if:wlan0", // the VPN hides the home network
		"system 10.8.0.0/24 if:tun0>if:wg0",
		"default 0.0.0.0/0 if:tun0>if:wg0",
		"mixed 192.168.1.0/24 if:wlan0>w", "mixed 192.168.1.0/24 if:wlan0>h",
		"mixed 192.168.1.0/24 if:tun0>w", "mixed 192.168.1.0/24 if:tun0>h",
		"own 192.168.1.0/24 w>h", // the narrower one wins
	} {
		if _, ok := got[want]; !ok {
			t.Errorf("not found: %s", want)
		}
		delete(got, want)
	}
	for k := range got {
		t.Errorf("not a conflict: %s", k)
	}
	c := findConflicts(routes, nil, tunnel, winner)
	for _, x := range c {
		if x.Kind == "system" && x.A.Net == "192.168.1.0/24" && strings.Join(x.A.Routes, " ") != "0.0.0.0/1 128.0.0.0/1 10.8.0.0/24" {
			t.Errorf("other routes of the VPN: %q", x.A.Routes)
		}
	}
}
