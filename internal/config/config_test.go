package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

func base() Config {
	c := Default()
	c.Profiles = []Profile{
		{ID: "a", Name: "A", Alias: "a", Hostname: "pc"},
		{ID: "b", Name: "B", Alias: "b", Hostname: "pc"},
	}
	return c
}

func TestValidate(t *testing.T) {
	port := Bridge{ID: "1", Kind: BridgePort, From: "a", To: "b", Proto: "tcp", ListenPort: 80, TargetHost: "nas", TargetPort: 80}
	subnet := func(from string, s ...string) Bridge {
		return Bridge{ID: "s", Kind: BridgeSubnet, From: from, To: map[string]string{"a": "b", "b": "a"}[from], Subnets: s}
	}
	fwd := Forward{ID: "f", Profile: "a", Proto: "tcp", ListenPort: 5000, TargetHost: "nas", TargetPort: 22}
	for _, tt := range []struct {
		name, code string
		edit       func(c *Config)
	}{
		{"ok", "", func(c *Config) { c.Bridges = []Bridge{port}; c.Forwards = []Forward{fwd} }},
		{"id cannot leave the data directory", "bad_id", func(c *Config) { c.Profiles[0].ID = "../x" }},
		{"alias twice", "alias_taken", func(c *Config) { c.Profiles[1].Alias = "A" }},
		{"control URL", "bad_control_url", func(c *Config) { c.Profiles[0].ControlURL = "file:///etc" }},
		{"bridge to itself", "bridge_same_network", func(c *Config) { b := port; b.To = "a"; c.Bridges = []Bridge{b} }},
		{"bridge port twice", "port_taken", func(c *Config) { c.Bridges = []Bridge{port, port} }},
		{"default route", "bad_subnet", func(c *Config) { c.Bridges = []Bridge{subnet("a", "0.0.0.0/0")} }},
		{"tailscale range", "bad_subnet", func(c *Config) { c.Bridges = []Bridge{subnet("a", "100.100.0.0/16")} }},
		{"overlap", "subnet_taken", func(c *Config) { c.Bridges = []Bridge{subnet("a", "10.0.0.0/8", "10.1.0.0/16")} }},
		{"same subnet both ways", "", func(c *Config) { c.Bridges = []Bridge{subnet("a", "10.0.0.0/8"), subnet("b", "10.0.0.0/8")} }},
		{"system target", "", func(c *Config) { b := subnet("a", "192.168.1.0/24"); b.To = "if:eth0"; c.Bridges = []Bridge{b} }},
		{"system to system", "", func(c *Config) { b := port; b.From, b.To = "if:Wi-Fi 2", "if:docker0"; c.Bridges = []Bridge{b} }},
		{"two devices for the system", "", func(c *Config) {
			b := port
			b.Kind, b.From = BridgeDevice, SystemAny
			c.Bridges = []Bridge{b, b}
		}},
		{"system reaches a subnet", "", func(c *Config) {
			b := subnet("a", "10.0.0.0/8")
			b.From, b.To = "if:eth0", "a"
			c.Bridges = []Bridge{b}
		}},
		{"one subnet twice in the system", "subnet_taken", func(c *Config) {
			x, y := subnet("a", "10.0.0.0/8"), subnet("b", "10.1.0.0/16")
			x.From, y.From = "if:eth0", SystemAny
			c.Bridges = []Bridge{x, y}
		}},
		{"subnet between system networks", "bridge_subnet_system", func(c *Config) {
			b := subnet("a", "10.0.0.0/8")
			b.From, b.To = "if:eth0", "if:docker0"
			c.Bridges = []Bridge{b}
		}},
		{"system without a name", "unknown_network", func(c *Config) { b := port; b.To = "if:"; c.Bridges = []Bridge{b} }},
		{"local port is the proxy", "port_taken", func(c *Config) { f := fwd; f.ListenPort = 11055; c.Forwards = []Forward{f} }},
		{"unknown network", "unknown_network", func(c *Config) { f := fwd; f.Profile = "x"; c.Forwards = []Forward{f} }},
		{"target", "bad_target", func(c *Config) { f := fwd; f.TargetHost = "a b"; c.Forwards = []Forward{f} }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := base()
			tt.edit(&c)
			err := c.Validate()
			var ce *Error
			if errors.As(err, &ce); (ce == nil) != (tt.code == "") || (ce != nil && ce.Code != tt.code) {
				t.Errorf("got %v, want %q", err, tt.code)
			}
		})
	}
}

func TestSaveLoad(t *testing.T) {
	dir := t.TempDir()
	c := base()
	c.Settings.ProxyPort = 4000
	if err := Save(dir, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil || len(got.Profiles) != 2 || got.Settings.ProxyPort != 4000 {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestSites(t *testing.T) {
	for in, want := range map[string]string{
		"https://echo.some-net.ts.net/login?redirect=%2F": "https://echo.some-net.ts.net/login?redirect=%2F echo.some-net.ts.net",
		"Example.com":           "https://Example.com example.com",
		"nas:8080":              "http://nas:8080 nas",
		"10.0.0.5:81":           "http://10.0.0.5:81 10.0.0.5",
		"http://[fd7a::1]:80/x": "http://[fd7a::1]:80/x fd7a::1",
		"приклад.укр":           "https://приклад.укр xn--80aikifvh.xn--j1amh",
		"ftp://x.y":             "", "https://u:p@x.y": "", "http://localhost:80": "", "http://127.0.0.1": "", "": "", "https://a b": "",
	} {
		c := Default()
		c.Profiles = []Profile{{ID: "a", Name: "A", Alias: "a", Hostname: "a"}}
		c.Sites = []Site{{ID: "1", URL: in, Profile: "a"}}
		got := ""
		if c.Validate() == nil {
			got = c.Sites[0].URL + " " + c.Sites[0].Host
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	s := Site{Host: "example.com"}
	if !s.Match("www.example.com") || s.Match("badexample.com") || (Site{Host: "10.0.0.5"}).Match("1.10.0.0.5") {
		t.Error("wrong match")
	}
}

func TestModesAndMerge(t *testing.T) {
	c := Default()
	c.Profiles = []Profile{{ID: "a", Name: "A", Alias: "net", Hostname: "h", Enabled: true}, {ID: "b", Name: "B", Alias: "b", Hostname: "h"}}
	c.Sites = []Site{{ID: "s", URL: "x.example", Profile: "a", Enabled: true}}
	c.Modes = []Mode{{ID: "m", Name: "M", Profiles: []string{"b", "gone"}}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(c.Modes[0].Profiles) != 1 {
		t.Error("a removed network stays in the mode")
	}
	c.Apply(c.Modes[0])
	if c.Profiles[0].Enabled || !c.Profiles[1].Enabled || c.Sites[0].Enabled {
		t.Errorf("mode: %+v", c)
	}

	other := Default()
	other.Profiles = []Profile{{ID: "z", Name: "Z", Alias: "net", Hostname: "h"}, {ID: "b", Name: "Old", Alias: "old", Hostname: "h"}}
	other.Merge(c, false)
	if err := other.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(other.Profiles) != 3 || other.Profile("a").Alias != "net-2" || other.Profile("b").Name != "B" || len(other.Sites) != 1 || len(other.Modes) != 1 {
		t.Errorf("merge: %+v", other)
	}
}

// A copy from somebody else must not open this computer without a question.
func TestMergeBridges(t *testing.T) {
	b := func(id string, port uint16) Bridge {
		return Bridge{ID: id, Kind: BridgePort, From: "a", To: SystemAny, ListenPort: port, TargetHost: "127.0.0.1", TargetPort: 22, Allow: []string{"10.0.0.1/32"}, Enabled: true}
	}
	from := Config{Bridges: []Bridge{b("same", 1), b("changed", 2), b("new", 3)},
		Forwards: []Forward{{ID: "local", ListenHost: "127.0.0.1", Enabled: true}, {ID: "all", ListenHost: "0.0.0.0", Enabled: true}}}
	on := func(open bool) (out string) {
		c := Default()
		c.Bridges = []Bridge{b("same", 1), b("changed", 1)}
		c.Merge(from, open)
		for _, b := range c.Bridges {
			out += fmt.Sprint(b.ID, b.Enabled, " ")
		}
		for _, f := range c.Forwards {
			out += fmt.Sprint(f.ID, f.Enabled, " ")
		}
		return out
	}
	if got := on(false); got != "sametrue changedfalse newfalse localtrue allfalse " {
		t.Error(got)
	}
	if got := on(true); strings.Contains(got, "false") || !from.Bridges[2].Enabled {
		t.Error(got)
	}
}

// Every kind of network can be used in the same places.
func TestAnyNetwork(t *testing.T) {
	c := Default()
	c.Profiles = []Profile{{ID: "a", Name: "A", Alias: "a", Hostname: "h"}}
	c.Modes = []Mode{{ID: "old", Name: "Old"}, {ID: "new", Name: "New", VPNs: []string{"nm:1"}}}
	for i, net := range []string{"a", "nm:1", "wg:office", "if:ztabc"} {
		id := fmt.Sprint(i)
		c.Devices = append(c.Devices, Device{ID: id, Net: net, Host: "10.0.0.7"})
		c.Sites = append(c.Sites, Site{ID: id, URL: "s" + id + ".example", Profile: net})
		c.Forwards = append(c.Forwards, Forward{ID: id, Profile: net, Proto: "tcp", ListenHost: "127.0.0.1", ListenPort: uint16(5000 + i), TargetHost: "10.0.0.7", TargetPort: 80})
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.Devices[1].Name != "10.0.0.7" || c.Modes[0].VPNs != nil || len(c.Modes[1].VPNs) != 1 {
		t.Errorf("%+v", c)
	}
	for name, d := range map[string]Device{"twice": {Net: "nm:1", Host: "10.0.0.7"}, "no network": {Net: "gone", Host: "10.0.0.8"}, "all networks": {Net: SystemAny, Host: "10.0.0.8"}, "no address": {Net: "a"}} {
		bad := c.Clone()
		bad.Devices = append(bad.Devices, d)
		if bad.Validate() == nil {
			t.Error(name)
		}
	}
	SetAdapters(map[string]string{"nm:1": "tun3"})
	defer SetAdapters(nil)
	if name, _ := SystemInterface("nm:1"); name != "tun3" {
		t.Error(name)
	}
	if name, sys := SystemInterface("nm:2"); !sys || name != "nm:2" {
		t.Error("a VPN that is off must not become another network: " + name)
	}
}

func TestAllow(t *testing.T) {
	for in, want := range map[string]string{"10.0.0.7": "10.0.0.7/32", "10.0.0.7/24": "10.0.0.0/24", "node:n1": "node:n1", "node:": "", "nas": "", "::1": "::1/128"} {
		c := Default()
		c.Profiles = []Profile{{ID: "a", Name: "A", Alias: "a", Hostname: "a"}}
		c.Bridges = []Bridge{{ID: "1", Kind: "device", From: "a", To: SystemAny, TargetHost: "x", Allow: []string{in}}}
		got := ""
		if c.Validate() == nil {
			got = c.Bridges[0].Allow[0]
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestLoadSafe(t *testing.T) {
	dir := t.TempDir()
	if _, r, err := LoadSafe(dir); err != nil || r != nil {
		t.Fatalf("a new user: %v %v", r, err)
	}
	c := Default()
	c.Settings.ProxyPort = 12345
	if err := Save(dir, c); err != nil {
		t.Fatal(err)
	}
	for what, b := range map[string][]byte{"cut": []byte(`{"settings":`), "empty": {}, "nonsense": []byte(`{"settings":{"proxyPort":-4}}`), "missing": nil} {
		os.Remove(path(dir))
		if b != nil {
			os.WriteFile(path(dir), b, 0o600)
		}
		got, r, err := LoadSafe(dir)
		if err != nil || r == nil || r.Kind != "restored" || got.Settings.ProxyPort != 12345 {
			t.Fatalf("%s: %+v %v", what, r, err)
		}
		if b != nil {
			if old, _ := os.ReadFile(r.File); !bytes.Equal(old, b) {
				t.Errorf("%s: the old file is not kept", what)
			}
		}
		if _, r, err := LoadSafe(dir); r != nil || err != nil {
			t.Errorf("%s: again %+v %v", what, r, err)
		}
	}
	os.WriteFile(path(dir), []byte("{"), 0o600)
	os.WriteFile(spare(dir), []byte("{"), 0o600)
	if got, r, err := LoadSafe(dir); err != nil || r == nil || r.Kind != "reset" || got.Settings.ProxyPort != Default().Settings.ProxyPort {
		t.Errorf("both broken: %+v %v", r, err)
	}
}
