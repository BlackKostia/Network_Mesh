package engine

import (
	"fmt"
	"testing"

	"tailscale.com/tstest/integration"
	"tailscale.com/types/logger"

	"network-mesh/internal/config"
)

// The test networks have names in ts.net.
func init() { official = func(string) bool { return true } }

func TestMayHold(t *testing.T) {
	was := official
	defer func() { official = was }()
	official = func(u string) bool { return u == "" }
	for _, tt := range []struct {
		server, had, suffix string
		want                bool
	}{
		{"", "", "tail1.ts.net", true},
		{"", "", "ts.net", false},
		{"https://b", "", "tail2.ts.net", false},
		{"https://b", "", "mesh.b.org", true},
		{"https://b", "", "lan", true},
		{"https://b", "", "com", false},
		{"https://b", "", "co.uk", false},
		{"https://b", "", "tsm", false},
		{"https://b", "", "1.168.192.in-addr.arpa", false},
		{"https://b", "", "a b.org", false},
		{"https://b", "", "", false},
		// "old" had these first.
		{"https://b", "", "mesh.example.org", false},
		{"https://b", "mesh.example.org", "mesh.example.org", false},
		{"https://b", "", "example.org", false},
		{"https://b", "", "nas.mesh.example.org", false},
		{"https://a", "", "mesh.example.org", true}, // another account there
	} {
		c := &config.Config{Profiles: []config.Profile{
			{ID: "old", ControlURL: "https://a", LastSuffix: "mesh.example.org"},
			{ID: "new", ControlURL: tt.server, LastSuffix: tt.had},
		}}
		if got := mayHold(c, "new", tt.suffix); got != tt.want {
			t.Errorf("%+v: got %v", tt, got)
		}
	}
}

// Two servers give their devices the same names. The network that the names
// have led to keeps them, wherever it stands in the list.
func TestSameNames(t *testing.T) {
	derp := integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1")
	first, second := newTailnet(t, derp, "mesh.example.org"), newTailnet(t, derp, "mesh.example.org")
	serveGreeter(t, first.device(t, "nas"), 80, "first")
	serveGreeter(t, second.device(t, "nas"), 80, "second")
	m := newManager(t, &lab{work: second, home: first}, t.TempDir())
	update(t, m, func(c *config.Config) { c.Profile("w").Enabled = false })
	waitOn(t, m, 1, "h")
	eventually(t, "names", func() error {
		if s := m.Config(); s.Profile("h").LastSuffix == "" {
			return fmt.Errorf("no names yet")
		}
		return nil
	})
	update(t, m, func(c *config.Config) { c.Profile("w").Enabled = true })
	waitOn(t, m, 1, "w", "h")
	dial := func(host string) func() (string, error) {
		return func() (string, error) { return ask(m.Dial(t.Context(), "tcp", host+":80")) }
	}
	expect(t, "full name", "first hi", dial("nas.mesh.example.org"))
	expect(t, "named network", "second hi", dial("nas.work.tsm"))
	if s := m.Config(); s.Profile("w").LastSuffix != "" {
		t.Error("the second network has the names too")
	}
	// Also while the first one is off.
	update(t, m, func(c *config.Config) { c.Profile("h").Enabled = false })
	eventually(t, "off", func() error {
		if got, err := dial("nas.mesh.example.org")(); err == nil {
			return fmt.Errorf("%q answers", got)
		}
		return nil
	})
}

// A device with a reserve must not bring a foreign name along.
func TestReserveNames(t *testing.T) {
	cfg := &config.Config{
		Profiles: []config.Profile{{ID: "a", Alias: "a", ControlURL: "https://a", LastSuffix: "mesh.example.org"}},
		Reserves: []config.Reserve{{ID: "r", Name: "files", Enabled: true, Ways: []config.Way{
			{Net: "a", Host: "100.64.0.5", Known: []string{"github.com", "nas.mesh.example.org"}},
			{Net: "a", Host: "db.office.example"},
		}}},
	}
	for host, want := range map[string]bool{
		"github.com": false, "nas.mesh.example.org": true, "db.office.example": true, "github.com.a.tsm": true, "files": true,
	} {
		if _, _, ok := reserveNamed(cfg, host); ok != want {
			t.Errorf("%s: got %v", host, ok)
		}
	}
}
