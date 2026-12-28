package router

import "testing"

const vpnKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

func TestParseWireGuard(t *testing.T) {
	good := "\ufeff[Interface] # from the service\r\nPrivateKey = " + vpnKey + "\r\nAddress = 10.2.0.2/32, fd00::2/128\nDNS = 10.2.0.1, x\nPostUp = reboot\n\n[Peer]\nPublicKey = " + vpnKey + "\nAllowedIPs = 0.0.0.0/0, ::/0\nEndpoint = nl-1.example.com:51820\n"
	w, err := ParseWireGuard(good)
	if err != nil || len(w.Addresses) != 1 || w.DNS.String() != "10.2.0.1" || w.Peer.Host != "nl-1.example.com" || w.Peer.Port != 51820 {
		t.Fatalf("%+v, %v", w, err)
	}
	for text, code := range map[string]string{
		"":       "rt_vpn_file",
		"client": "rt_vpn_file",
		"[Interface]\nPrivateKey = x'\nset a=b\nAddress = 10.2.0.2\n[Peer]\nPublicKey = " + vpnKey + "\nAllowedIPs = 0.0.0.0/0\nEndpoint = a:1":                      "rt_vpn_file",
		"[Interface]\nPrivateKey = " + vpnKey + "\nAddress = 10.2.0.2\n[Peer]\nPublicKey = " + vpnKey + "\nAllowedIPs = 0.0.0.0/0\nEndpoint = a'b:1":                 "rt_vpn_file",
		"[Interface]\nPrivateKey = " + vpnKey + "\nAddress = 10.2.0.2\n[Peer]\nPublicKey = " + vpnKey + "\nAllowedIPs = 0.0.0.0/0\nEndpoint = [fe80::1%a' b]:1":      "rt_vpn_file",
		"[Interface]\nPrivateKey = " + vpnKey + "\nAddress = 10.2.0.2\n[Peer]\nPublicKey = " + vpnKey + "\nAllowedIPs = 10.0.0.0/8\nEndpoint = a:1":                  "rt_vpn_part",
		"[Interface]\nPrivateKey = " + vpnKey + "\nAddress = fd00::1\n[Peer]\nPublicKey = " + vpnKey + "\nAllowedIPs = 0.0.0.0/1, 128.0.0.0/1\nEndpoint = 1.2.3.4:1": "rt_vpn_file",
	} {
		_, err := ParseWireGuard(text)
		if e, _ := err.(*Error); e == nil || e.Code != code {
			t.Errorf("%q: %v", text, err)
		}
	}
}
