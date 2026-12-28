package vpn

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/godbus/dbus/v5"

	"network-mesh/internal/config"
)

func wgProfile(port uint32, allowed, endpoint string) profile {
	p := profile{}
	p.set("connection", "type", "wireguard")
	p.set("connection", "id", "x")
	p.set("wireguard", "listen-port", port)
	peer := map[string]dbus.Variant{"public-key": dbus.MakeVariant(key1), "allowed-ips": dbus.MakeVariant([]string{allowed})}
	if endpoint != "" {
		peer["endpoint"] = dbus.MakeVariant(endpoint)
	}
	p.set("wireguard", "peers", []map[string]dbus.Variant{peer})
	return p
}

func TestSetOnly(t *testing.T) {
	for _, before := range []func(p profile){
		func(profile) {},
		func(p profile) { p.set("ipv4", "dns-search", []string{"~", "corp.example"}) },
		func(p profile) { p.set("ipv4", "never-default", true); p.set("wireguard", "peer-routes", false) },
	} {
		p := wgProfile(0, "0.0.0.0/0", "a:1")
		before(p)
		search, never, routes := get[[]string](p, "ipv4", "dns-search"), get[bool](p, "ipv4", "never-default"), p.peerRoutes()
		if p.takesAll() == never || p.only() {
			t.Errorf("at first: %+v", p)
		}
		if !p.setOnly(true) || p.setOnly(true) || !p.only() || p.takesAll() || p.peerRoutes() || !get[bool](p, "ipv6", "never-default") || slices.Contains(get[[]string](p, "ipv4", "dns-search"), "~") {
			t.Errorf("only: %+v", p)
		}
		if !p.setOnly(false) || p.only() || !slices.Equal(get[[]string](p, "ipv4", "dns-search"), search) || get[bool](p, "ipv4", "never-default") != never || p.peerRoutes() != routes {
			t.Errorf("back: %+v", p)
		}
	}
	// OpenVPN has no part for WireGuard, and must not get one.
	o := profile{}
	o.set("connection", "type", "vpn")
	if o.setOnly(true); !o.only() || o["wireguard"] != nil {
		t.Errorf("%+v", o)
	}
}

func TestBesidesOthers(t *testing.T) {
	const all, some = "0.0.0.0/0", "10.8.0.0/24"
	on := func(p profile) map[string]profile { return map[string]profile{"nm:other": p} }
	code := func(err error) string {
		var e *config.Error
		if errors.As(err, &e) {
			return e.Code + " " + e.Detail
		}
		return ""
	}
	chosen := wgProfile(0, all, "a:1")
	chosen.setOnly(true)
	for name, c := range map[string]struct {
		p, other profile
		port     uint32
		err      string
	}{
		"both take all":     {wgProfile(0, all, "a:1"), wgProfile(0, all, "b:1"), 0, "vpn_both nm:other"},
		"one for programs":  {wgProfile(0, all, "a:1"), chosen, 0, ""},
		"same port":         {wgProfile(51820, some, "a:1"), wgProfile(51820, some, "b:1"), 0, ""},
		"other port":        {wgProfile(51821, some, "a:1"), wgProfile(51820, some, "b:1"), 51821, ""},
		"others turn to it": {wgProfile(51820, some, ""), wgProfile(51820, some, "b:1"), 51820, "vpn_port x"},
	} {
		if _, err := c.p.besidesOthers(on(c.other)); code(err) != c.err || c.p.port() != c.port {
			t.Errorf("%s: %v, port %d", name, err, c.p.port())
		}
	}
}

// TestOnlyKept needs a NetworkManager that may be played with. In Ubuntu it
// keeps connections in files of netplan, which know only some of the settings.
func TestOnlyKept(t *testing.T) {
	if os.Getenv("NM_TEST_ONLY") == "" {
		t.Skip("NM_TEST_ONLY is not set")
	}
	file := filepath.Join(t.TempDir(), "nm-only.conf")
	text := "[Interface]\nPrivateKey = " + key2 + "\nListenPort = 51820\nAddress = 10.8.0.2/24\nDNS = 10.8.0.1\n[Peer]\nPublicKey = " + key1 + "\nPresharedKey = " + key2 + "\nAllowedIPs = 0.0.0.0/0\nEndpoint = 192.0.2.1:51820\n"
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	id, err := Import(file)
	if err != nil {
		t.Fatal(err)
	}
	defer Remove(id)
	_, uuid := split(id)
	show := func() string {
		out, err := system("nmcli", "-s", "-t", "-f", "wireguard,ipv4,ipv6", "connection", "show", uuid)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	only := func() bool {
		l := Find(nil).VPNs
		i := slices.IndexFunc(l, func(v VPN) bool { return v.ID == id })
		return l[i].CanOnly && l[i].Only
	}
	keys, err := Secrets(id)
	if err != nil {
		t.Fatal(err)
	}
	before := show()
	if err := SetOnly("", id, true); err != nil || !only() {
		t.Fatal(err, show())
	}
	if err := SetOnly("", id, false); err != nil || only() {
		t.Fatal(err, show())
	}
	if after := show(); after != before {
		t.Errorf("got\n%s\nwant\n%s", after, before)
	}
	if now, err := Secrets(id); err != nil || !reflect.DeepEqual(now, keys) || keys.Shared[key1] != key2 {
		t.Error("the keys have changed", err)
	}
}

// Encrypted packets of a VPN for programs must not go into the one that has the
// whole internet.
func TestMarkWith(t *testing.T) {
	only := func(mark uint32) profile {
		p := wgProfile(0, "0.0.0.0/0", "")
		p.setOnly(true)
		p.set("wireguard", "fwmark", mark)
		return p
	}
	all := func(mark uint32) profile {
		p := wgProfile(0, "0.0.0.0/0", "")
		p.set("wireguard", "fwmark", mark)
		return p
	}
	for name, c := range map[string]struct {
		p, other    profile
		want, wants uint32
		again       bool
	}{
		"for programs beside a whole one": {only(ownMark), all(0), ownMark, ownMark, true},
		"both are marked":                 {only(ownMark), all(ownMark), ownMark, ownMark, false},
		"the user has marked the other":   {only(ownMark), all(7), 7, 7, false},
		"a whole one comes later":         {all(0), only(ownMark), ownMark, ownMark, false},
		"two for programs":                {only(ownMark), only(ownMark), ownMark, ownMark, false},
		"alone":                           {all(0), wgProfile(0, "10.9.0.0/24", ""), 0, 0, false},
	} {
		_, again := c.p.markWith(map[string]profile{"nm:x": c.other})
		if c.p.mark() != c.want || c.other.mark() != c.wants || (again != "") != c.again {
			t.Errorf("%s: %x, %x, again %q", name, c.p.mark(), c.other.mark(), again)
		}
	}
}

func TestNameTunnel(t *testing.T) {
	for _, tt := range []struct{ dev, kind, want string }{{"", "", "tun-01234abcd"}, {"tun", "", "tun-01234abcd"}, {"", "tap", "tap-01234abcd"}, {"work", "tun", "work"}} {
		p := profile{}
		p.set("connection", "type", "vpn")
		p.set("connection", "uuid", "1234abcd-2222-3333-4444-555555555555")
		p.set("vpn", "service-type", "org.freedesktop.NetworkManager.openvpn")
		p.set("vpn", "data", map[string]string{"dev": tt.dev, "dev-type": tt.kind, "remote": "vpn.example.net"})
		q := p.clone()
		if q.setOnly(true); q.tunnel() != tt.want || get[map[string]string](q, "vpn", "data")["remote"] == "" {
			t.Errorf("%+v: %q", tt, q.tunnel())
		}
		if get[map[string]string](p, "vpn", "data")["dev"] != tt.dev {
			t.Error("the settings from before are changed, too")
		}
	}
}
