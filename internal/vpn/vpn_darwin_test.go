package vpn

import (
	"os"
	"reflect"
	"testing"
)

func TestParseServices(t *testing.T) {
	const text = `Available network connection services in the current set (*=enabled):
* (Disconnected)   8E0C7F5B-1111-4222-8333-444455556666 VPN (com.wireguard.macos) "home (2)"                   [VPN:com.wireguard.macos]
* (Connected)      9E0C7F5B-1111-4222-8333-444455556666 PPP --> L2TP       "Work"                             [PPP:L2TP]
  (Invalid)        AE0C7F5B-1111-4222-8333-444455556666 IPSec              "Old"                              [IPSec]
`
	want := []service{
		{"8E0C7F5B-1111-4222-8333-444455556666", "home (2)", "Disconnected", "com.wireguard.macos"},
		{"9E0C7F5B-1111-4222-8333-444455556666", "Work", "Connected", ""},
		{"AE0C7F5B-1111-4222-8333-444455556666", "Old", "Invalid", ""},
	}
	if got := parseServices(text); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestOthers(t *testing.T) {
	known := []VPN{{Kind: "WireGuard", On: true, Devs: []string{"utun4"}}, {Kind: "VPN", On: true}}
	got := others(known, []string{"utun4", "utun5", "utun6"})
	if len(got) != 1 || got[0].Name != "utun6" || !got[0].Fixed {
		t.Errorf("got %+v", got)
	}
}

// TestList prints what this Mac has, for packaging/macos/check-vpn.sh.
func TestList(t *testing.T) {
	if os.Getenv("NM_VPN_LIST") == "" {
		t.Skip("set NM_VPN_LIST")
	}
	l := Find(nil)
	for _, v := range l.VPNs {
		t.Logf("VPN: %s %s %v %v", v.ID, v.Kind, v.On, v.Devs)
	}
	t.Logf("hidden: %v", l.Hidden)
}
