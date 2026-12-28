package vpn

import (
	"testing"

	"network-mesh/internal/netsetup"
)

func TestMarkQuiet(t *testing.T) {
	defer func(f func([]string) []netsetup.Counter) { counters = f }(counters)
	counters = func([]string) []netsetup.Counter {
		return []netsetup.Counter{{Name: "asks", Out: 2368}, {Name: "works", In: 92, Out: 2368}, {Name: "idle"}, {Name: "tun0", Out: 100}}
	}
	l := []VPN{{Kind: "WireGuard", Devs: []string{"asks"}}, {Kind: "WireGuard", Devs: []string{"works"}}, {Kind: "WireGuard", Devs: []string{"idle"}}, {Kind: "OpenVPN", Devs: []string{"tun0"}}, {Kind: "WireGuard"}}
	markQuiet(l)
	for i, v := range l {
		if v.Quiet != (i == 0) {
			t.Errorf("%+v", v)
		}
	}
}
