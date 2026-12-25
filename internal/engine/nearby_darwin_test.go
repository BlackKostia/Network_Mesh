package engine

import (
	"net/netip"
	"slices"
	"testing"
)

func TestNeighborsText(t *testing.T) {
	got := parseARP(`? (192.168.1.1) at aa:bb:cc:dd:ee:1 on en0 ifscope [ethernet]
? (192.168.1.9) at (incomplete) on en0 ifscope [ethernet]
? (192.168.1.255) at ff:ff:ff:ff:ff:ff on en0 ifscope [ethernet]
? (224.0.0.251) at 1:0:5e:0:0:fb on en0 ifscope permanent [ethernet]
`)
	if want := []neighbor{{"en0", netip.MustParseAddr("192.168.1.1"), [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 1}}}; !slices.Equal(got, want) {
		t.Errorf("neighbours: %v", got)
	}
	gates := parseGateway("   route to: default\ndestination: default\n    gateway: 192.168.1.1\n  interface: en0\n")
	if want := []netip.Addr{netip.MustParseAddr("192.168.1.1")}; !slices.Equal(gates, want) {
		t.Errorf("gateway: %v", gates)
	}
}
