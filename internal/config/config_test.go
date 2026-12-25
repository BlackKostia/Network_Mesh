package config

import (
	"errors"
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
