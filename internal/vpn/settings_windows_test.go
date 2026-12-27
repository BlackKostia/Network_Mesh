package vpn

import (
	"slices"
	"strings"
	"testing"
)

func TestChanged(t *testing.T) {
	const text = "[Interface]\nPrivateKey = yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk=\nAddress = 10.0.0.1/24, fd00::1/64\nDNS = 10.0.0.9, home.example\nPostUp = echo hi\nTable = off\n\n" +
		"[Peer]\nPublicKey = xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg=\nPresharedKey = /UwcSPg38hW/D9Y3tcS1FOV0K1wuURMbS0sesJEP5ak=\nAllowedIPs = 0.0.0.0/0\nEndpoint = [2001:db8::1]:51820\n"
	s, err := settingsOf("office", text)
	if err != nil {
		t.Fatal(err)
	}
	if w := s.WireGuard; w.PeerRoutes || w.PrivateKey != "" || w.Peers[0].SharedKey != "" || w.Peers[0].Endpoint != "[2001:db8::1]:51820" || !slices.Equal(s.Search, []string{"home.example"}) || !slices.Equal(s.DNS, []string{"10.0.0.9"}) {
		t.Errorf("%+v %+v", s, w)
	}
	same, err := changed("office", text, s)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(text) {
		if !strings.Contains(same, line) {
			t.Errorf("%q is lost in %q", line, same)
		}
	}
	if out, err := withoutCommands("office", text); err != nil || strings.Contains(out, "PostUp") || !strings.Contains(out, "Table = off") {
		t.Errorf("%q %v", out, err)
	}
	// A new key of the server keeps the shared one.
	s.WireGuard.Peers[0].PublicKey = "TrMvSoP4jYQlY6RIzBgbssQqY3vxI2Pi+y71lOWWXX0="
	s.WireGuard.Addresses, s.WireGuard.MTU, s.WireGuard.Port = []string{"10.0.0.2"}, 1300, 51820
	after, err := changed("office", text, s)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"PublicKey = TrMvSoP4", "PresharedKey = /UwcSPg38", "Address = 10.0.0.2/32\n", "MTU = 1300\n", "ListenPort = 51820\n", "PostUp = echo hi\n", "Table = off\n"} {
		if !strings.Contains(after, line) {
			t.Errorf("%q is not in %q", line, after)
		}
	}
	for what, wrong := range map[string]func(*Settings){
		"a small MTU":         func(s *Settings) { s.WireGuard.MTU = 10 },
		"a large port":        func(s *Settings) { s.WireGuard.Port = 70000 },
		"a line in a server":  func(s *Settings) { s.WireGuard.Peers[0].Endpoint = "a\nPostUp = calc\nb:1" },
		"a line in a domain":  func(s *Settings) { s.Search = []string{"a\nPostUp = calc"} },
		"a line in a zone":    func(s *Settings) { s.DNS = []string{"fe80::1%a\nPostUp = calc"} },
		"a wrong key":         func(s *Settings) { s.WireGuard.PrivateKey = "x" },
		"no WireGuard at all": func(s *Settings) { s.WireGuard = nil },
	} {
		s, _ := settingsOf("office", text)
		wrong(&s)
		if out, err := changed("office", text, s); err == nil {
			t.Errorf("%s gives %q", what, out)
		}
	}
}
