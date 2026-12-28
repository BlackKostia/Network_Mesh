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
