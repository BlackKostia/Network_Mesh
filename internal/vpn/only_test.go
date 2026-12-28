package vpn

import (
	"strings"
	"testing"
)

func TestOnly(t *testing.T) {
	wg := "[Interface]\nPrivateKey = x\ntable = auto\n\n[Peer]\nAllowedIPs = 0.0.0.0/0\n"
	on := onlyWireGuard(wg, true)
	if on != "[Interface]\nTable = off\nPrivateKey = x\n\n[Peer]\nAllowedIPs = 0.0.0.0/0\n" || onlyWireGuard(on, true) != on {
		t.Errorf("%s", on)
	}
	if off := onlyWireGuard(on, false); strings.Contains(off, "Table") || !strings.Contains(off, "AllowedIPs") {
		t.Errorf("%s", off)
	}
	for ips, much := range map[string]bool{"10.7.0.0/24, fd00::/64": false, "10.0.0.0/8,fc00::/7": false, "10.7.0.5": false, "10.7.0.0/24, ::/0": true, "0.0.0.0/1, 128.0.0.0/1 # all": true, "0.0.0.0/5, 8.0.0.0/7": true} {
		if got := onlyWireGuard("[Interface]\n[Peer]\nallowedips = "+ips+"\n", true); strings.Contains(got, "Table") != much {
			t.Errorf("%s: %s", ips, got)
		}
	}
	if own := "[Interface]\nTable = off\n[Peer]\nAllowedIPs = 10.7.0.0/24\n"; onlyWireGuard(own, true) != own {
		t.Error("a line of the user's own is gone")
	}
	ovpn := "client\nremote a 1\nredirect-gateway def1\n<ca>\nredirect-gateway\n</ca>\nverb 3"
	on = onlyOpenVPN(ovpn, true)
	if !isOnlyOpenVPN(on) || strings.Contains(on, "\nredirect-gateway def1") || !strings.Contains(on, "<ca>\nredirect-gateway\n</ca>") || onlyOpenVPN(on, true) != on {
		t.Errorf("%s", on)
	}
	if off := onlyOpenVPN(on, false); off != ovpn+"\n" {
		t.Errorf("%q", off)
	}
}

func TestBesides(t *testing.T) {
	in := "[Interface]\nAddress = 10.0.0.2/32\n[Peer]\nAllowedIPs = 0.0.0.0/0, ::/0, 10.0.0.0/8 # all\nEndpoint = a:1\n"
	want := "[Interface]\nAddress = 10.0.0.2/32\n[Peer]\nAllowedIPs = 0.0.0.0/1, 128.0.0.0/1, ::/1, 8000::/1, 10.0.0.0/8 # all\nEndpoint = a:1\n"
	if got := besides(in); got != want || besides(got) != want {
		t.Errorf("%q", got)
	}
	if got := alone(besides(in)); got != in {
		t.Errorf("%q", got)
	}
	// "Change" writes the list anew.
	if got := alone("[Peer]\nAllowedIPs = 10.0.0.0/8, 128.0.0.0/1, ::/1, 0.0.0.0/1\n"); got != "[Peer]\nAllowedIPs = 10.0.0.0/8, ::/1, 0.0.0.0/0\n" {
		t.Errorf("%q", got)
	}
}
