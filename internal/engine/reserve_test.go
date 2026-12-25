package engine

import (
	"fmt"
	"net"
	"net/netip"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"network-mesh/internal/config"
)

func TestReserve(t *testing.T) {
	l := newLab(t)
	m := newManager(t, l, t.TempDir())
	waitOn(t, m, 2, "w", "h")
	local := freePort(t)
	update(t, m, func(c *config.Config) {
		c.Settings.AllApps, c.Settings.PoolNet, c.Settings.VirtualNet = true, "198.18.0.0/16", "10.213.77.0/24"
		c.Reserves = []config.Reserve{{ID: "r", Name: "db", Enabled: true, Ways: []config.Way{{Net: "w", Host: "server.work-net.ts.net"}, {Net: "h", Host: "nas"}}}}
		c.Forwards = []config.Forward{{ID: "f", Name: "db", Profile: "w", Proto: "tcp", ListenPort: local, TargetHost: "server", TargetPort: 80, Enabled: true}}
		c.Bridges = []config.Bridge{{ID: "b", Kind: config.BridgePort, From: "h", To: "w", Proto: "tcp", ListenPort: 8080, TargetHost: "server", TargetPort: 80, Enabled: true}}
	})
	m.mu.Lock()
	m.book = openBook(m.dir, netip.MustParsePrefix("198.18.0.0/16"))
	b := m.book
	m.mu.Unlock()
	open := func(addr string) func() (string, error) {
		return func() (string, error) { return ask(m.Dial(t.Context(), "tcp", addr)) }
	}
	port := func() (string, error) {
		c, err := dialLocal(local)
		return ask(c, err)
	}
	active := func(want int) {
		t.Helper()
		eventually(t, "active way", func() error {
			if r := m.Reserves()[0]; r.Active != want {
				return fmt.Errorf("%+v", r)
			}
			return nil
		})
	}
	expect(t, "main way", "work-server hi", open("db.tsm:80"))
	expect(t, "local port", "work-server hi", port)
	active(0)
	eventually(t, "names are remembered", func() error {
		if c := m.Config(); len(c.Reserves[0].Ways[1].Known) < 4 {
			return fmt.Errorf("%+v", c.Reserves[0].Ways)
		}
		return nil
	})

	update(t, m, func(c *config.Config) { c.Profile("w").Enabled = false })
	for name, f := range map[string]func() (string, error){
		"its name": open("db.tsm:80"), "full name": open("server.work-net.ts.net:80"), "with the network": open("server.work.tsm:80"), "local port": port,
	} {
		expect(t, name+" while the network is off", "home-nas hi", f)
	}
	active(1)
	// Names must not disappear together with the network.
	for _, name := range []string{"db.tsm", "server.work-net.ts.net"} {
		code, ip := question(t, m, name, dnsmessage.TypeA)
		addr, _ := netip.ParseAddr(ip)
		to, ok := b.lookup(addr)
		if code != 0 || !ok {
			t.Fatalf("%s: %v %s", name, code, ip)
		}
		expect(t, name, "home-nas hi", func() (string, error) { return ask(m.dialTarget(t.Context(), "tcp", to, 80)) })
	}
	// The only way left would lead back into the network that the bridge
	// starts in.
	eventually(t, "bridge waits", func() error {
		if s := m.State().Bridges[0].LinkState; s.State != "waiting" {
			return fmt.Errorf("%+v", s)
		}
		return nil
	})

	update(t, m, func(c *config.Config) { c.Profile("w").Enabled = true })
	expect(t, "back to the main way", "work-server hi", open("db.tsm:80"))
	active(0)

	// The device is gone, but its network does not know that yet.
	l.workServer.Close()
	began := time.Now()
	if got, err := open("db.tsm:80")(); got != "home-nas hi" || time.Since(began) > 6*time.Second {
		t.Errorf("silent device: %q, %v after %v", got, err, time.Since(began))
	}
	active(1)
	began = time.Now()
	if got, err := port(); got != "home-nas hi" || time.Since(began) > headStart {
		t.Errorf("the second connection waited too: %q, %v after %v", got, err, time.Since(began))
	}
}

func TestReserveConfig(t *testing.T) {
	c := config.Default()
	c.Profiles = []config.Profile{{ID: "w", Name: "W", Alias: "w", Hostname: "a"}, {ID: "h", Name: "H", Alias: "h", Hostname: "a"}}
	r := config.Reserve{ID: "r", Name: "Nas", Enabled: true, Ways: []config.Way{{Net: "w", Host: "NAS."}, {Net: "if:wg0", Host: "10.9.0.5"}}}
	c.Reserves = []config.Reserve{r}
	c.Sites = []config.Site{{ID: "s", URL: "x.org", Profile: "w", Backup: "h"}, {ID: "t", URL: "y.org", Profile: "w"}}
	if err := c.Validate(); err != nil || c.Reserves[0].Name != "nas" || c.Reserves[0].Ways[0].Host != "nas" {
		t.Fatal(err, c.Reserves)
	}
	if _, i, ok := reserveNamed(&c, "10.9.0.5"); !ok || i != 1 {
		t.Error("an address of another VPN is not found")
	}
	if _, _, ok := reserveNamed(&c, "nas.h.tsm"); ok {
		t.Error("found in the wrong network")
	}
	one := c.Clone()
	one.Reserves[0].Ways = one.Reserves[0].Ways[:1]
	if one.Validate() == nil {
		t.Error("one way is accepted")
	}
	c.DropNetwork("w")
	if len(c.Reserves) != 0 || len(c.Sites) != 1 || c.Sites[0].Profile != "h" || c.Sites[0].Backup != "" {
		t.Errorf("after the network is removed: %+v %+v", c.Reserves, c.Sites)
	}
}

func dialLocal(port uint16) (net.Conn, error) {
	return net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 10*time.Second)
}
