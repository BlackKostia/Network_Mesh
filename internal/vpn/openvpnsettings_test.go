package vpn

import (
	"reflect"
	"strings"
	"testing"

	"network-mesh/internal/ovpn"
)

const ovConf = `client
dev tun
remote vpn.example 1194 udp
remote 2001:db8::1 443 tcp
auth-user-pass
redirect-gateway def1 bypass-dhcp
route 10.1.0.0 255.255.0.0
route 10.2.0.7
route 10.3.0.0 255.255.255.0 net_gateway
route-ipv6 fd00::/8
dhcp-option DNS 10.0.0.1
dhcp-option DOMAIN corp.example
cipher AES-128-CBC
tls-auth ta.key 1
<ca>
remote not a line
</ca>
`

func TestOpenVPNSettings(t *testing.T) {
	login := ovpn.Login{User: "bob", Password: "pw"}
	s := openvpnSettings("work", ovConf, login)
	want := Settings{ID: "ovpn:work", Kind: "OpenVPN", Name: "work", Basic: true, Metric: -1, User: "bob", Default: true,
		Remote: "vpn.example:1194:udp, [2001:db8::1]:443:tcp", Routes: []string{"10.1.0.0/16", "10.2.0.7/32", "fd00::/8"}, DNS: []string{"10.0.0.1"}, Search: []string{"corp.example"},
		Text: "client\ndev tun\nroute 10.3.0.0 255.255.255.0 net_gateway\ncipher AES-128-CBC\ntls-auth ta.key 1\n"}
	if !reflect.DeepEqual(s, want) {
		t.Errorf("%+v", s)
	}
	parts := map[string][]byte{"ta.key": nil}
	there := func(file string) bool { return file == "ta.key" }
	same := func(s Settings, login ovpn.Login) string {
		t.Helper()
		conf, l, err := openvpnChanged("work", ovConf, login, s, there)
		if err != nil {
			t.Fatal(err)
		}
		if err := (ovpn.Files{Conf: conf, Parts: parts}).Check(); err != nil {
			t.Errorf("%v in\n%s", err, conf)
		}
		s.Password, s.CertPassword = "", ""
		if got := openvpnSettings("work", conf, l); !reflect.DeepEqual(got, s) {
			t.Errorf("got  %+v\nwant %+v", got, s)
		}
		return conf
	}
	if conf := same(s, login); !strings.Contains(conf, "def1 bypass-dhcp") || !strings.Contains(conf, "remote not a line") {
		t.Error(conf)
	}
	s.Remote, s.Default, s.IgnoreRoutes, s.IgnoreDNS, s.Routes = "[fd00::1], other.example:443:tcp", false, true, true, []string{"10.9.0.0/16 via 10.8.0.1", "0.0.0.0/0"}
	s.DNS, s.Search, s.User, s.Text = nil, nil, "eve", "client\ndev tun\ncompress lz4\n"
	conf := same(s, login)
	for _, line := range []string{"remote fd00::1\n", `pull-filter ignore "route "`, "pull-filter ignore redirect-\n", "route 10.9.0.0 255.255.0.0 10.8.0.1\n"} {
		if !strings.Contains(conf, line) {
			t.Errorf("no %q in\n%s", line, conf)
		}
	}

	// It stays only for chosen programs.
	conf, _, err := openvpnChanged("work", onlyOpenVPN(ovConf, true), login, want, there)
	if err != nil || !isOnlyOpenVPN(conf) || openvpnSettings("work", conf, login).Default != true {
		t.Errorf("%v\n%s", err, conf)
	}
	if _, l, _ := openvpnChanged("work", ovConf, login, func() Settings { x := want; x.Password = "new"; return x }(), there); l != (ovpn.Login{User: "bob", Password: "new"}) {
		t.Errorf("%+v", l)
	}
	// The saved passwords do not go to another server.
	saved := ovpn.Login{User: "bob", Password: "pw", Key: "k"}
	for name, c := range map[string]struct {
		change func(*Settings)
		keeps  bool
	}{
		"nothing": {func(*Settings) {}, true}, "routes": {func(s *Settings) { s.Routes, s.Default, s.IgnoreDNS, s.DNS = nil, false, true, nil }, true},
		"line ends": {func(s *Settings) { s.Text = strings.ReplaceAll(s.Text, "\n", "\r\n") + "\r\n" }, true},
		"server":    {func(s *Settings) { s.Remote = "evil.example:1194:udp" }, false}, "user": {func(s *Settings) { s.User = "eve" }, false},
		"proof": {func(s *Settings) { s.Text = strings.Replace(s.Text, "cipher AES-128-CBC\n", "", 1) }, false},
	} {
		x := want
		c.change(&x)
		_, l, err := openvpnChanged("work", ovConf, saved, x, there)
		if kept := l.Password == "pw" && l.Key == "k"; err != nil || kept != c.keeps || !kept && (l.Password != "" || l.Key != "") {
			t.Errorf("%s: %+v %v", name, l, err)
		}
	}
	for name, change := range map[string]func(*Settings){
		"endpoint": func(s *Settings) { s.Remote = "a b" }, "no server": func(s *Settings) { s.Remote = " " }, "port": func(s *Settings) { s.Remote = "a:0" },
		"proto": func(s *Settings) { s.Remote = "a:1:up" }, "route": func(s *Settings) { s.Routes = []string{"x"} }, "block": func(s *Settings) { s.Text = "<key>\n</key>\n" },
		"file": func(s *Settings) { s.Text = "key C:\\x\n" }, "domain": func(s *Settings) { s.Search = []string{"a\nup x"} },
	} {
		x := want
		change(&x)
		if _, _, err := openvpnChanged("work", ovConf, login, x, there); err == nil {
			t.Errorf("%s is taken", name)
		}
	}
	// Whatever runs a program is left out.
	x := want
	x.Text = "client\nup evil\n"
	if conf, _, err := openvpnChanged("work", ovConf, login, x, there); err != nil || strings.Contains(conf, "evil") {
		t.Error("a program is taken")
	}
}
