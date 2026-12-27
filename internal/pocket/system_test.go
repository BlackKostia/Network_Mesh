package pocket

import (
	"net/netip"
	"slices"
	"testing"
)

// A Wi-Fi says itself how large it is, which may be wrong.
func TestLocal(t *testing.T) {
	for addr, want := range map[string]string{
		"192.168.1.5/24": "192.168.1.0/24", "10.1.2.3/8": "10.0.0.0/8", "172.20.1.5/16": "172.20.0.0/16", "fd12:3456::5/64": "fd12:3456::/64",
		"10.1.2.3/1": "10.0.0.0/8", "172.20.1.5/8": "172.16.0.0/12", "192.168.1.5/2": "192.168.0.0/16", "192.168.1.5/0": "192.168.0.0/16", "fd12::5/3": "fc00::/7",
		"8.8.8.5/24": "", "2001:db8::5/64": "", "10.1.2.3/32": "", "169.254.3.4/16": "",
	} {
		var s system
		s.set(System{Interfaces: []Interface{{Name: "wlan0", Addrs: []string{addr}}}, Default: "wlan0"})
		var wanted []netip.Prefix
		if want != "" {
			wanted = append(wanted, netip.MustParsePrefix(want))
		}
		if got := s.local(); !slices.Equal(got, wanted) {
			t.Errorf("%s: got %v, want %v", addr, got, wanted)
		}
	}
}
