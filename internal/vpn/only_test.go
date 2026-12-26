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
	ovpn := "client\nremote a 1\nredirect-gateway def1\n<ca>\nredirect-gateway\n</ca>\nverb 3"
	on = onlyOpenVPN(ovpn, true)
	if !isOnlyOpenVPN(on) || strings.Contains(on, "\nredirect-gateway def1") || !strings.Contains(on, "<ca>\nredirect-gateway\n</ca>") || onlyOpenVPN(on, true) != on {
		t.Errorf("%s", on)
	}
	if off := onlyOpenVPN(on, false); off != ovpn+"\n" {
		t.Errorf("%q", off)
	}
}
