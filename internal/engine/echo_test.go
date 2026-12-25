package engine

import (
	"context"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"

	"network-mesh/internal/config"

	"tailscale.com/ipn"
	"tailscale.com/tailcfg"
)

// Pings through a bridge to a subnet follow the list of allowed devices too.
func TestBridgePing(t *testing.T) {
	if os.Getuid() != 0 || exec.Command("ip", "addr", "add", "192.0.2.9/24", "dev", "lo").Run() != nil {
		t.Skip("needs root and Linux")
	}
	defer exec.Command("ip", "addr", "del", "192.0.2.9/24", "dev", "lo").Run()
	l := newLab(t)
	m := newManager(t, l, t.TempDir())
	waitOn(t, m, 2, "w", "h")
	set := func(on bool, allow ...string) {
		update(t, m, func(c *config.Config) {
			c.Bridges = []config.Bridge{{ID: "s", Kind: "subnet", From: "w", To: config.SystemAny, Subnets: []string{"192.0.2.0/24"}, Enabled: on, Allow: allow}}
		})
	}
	set(true)
	eventually(t, "the subnet is announced", func() error {
		for _, n := range l.work.control.AllNodes() {
			if n.Hostinfo.Hostname() == "many-w" && n.Hostinfo.RoutableIPs().Len() > 0 {
				l.work.control.SetSubnetRoutes(n.Key, n.Hostinfo.RoutableIPs().AsSlice())
				return nil
			}
		}
		return context.DeadlineExceeded
	})
	lc, err := l.workPC.LocalClient()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lc.EditPrefs(t.Context(), &ipn.MaskedPrefs{Prefs: ipn.Prefs{RouteAll: true}, RouteAllSet: true}); err != nil {
		t.Fatal(err)
	}
	ping := func(ip netip.Addr, wait time.Duration) error {
		ctx, cancel := context.WithTimeout(t.Context(), wait)
		defer cancel()
		_, err := lc.Ping(ctx, ip, tailcfg.PingICMP)
		return err
	}
	behind := netip.MustParseAddr("192.0.2.9")
	eventually(t, "a ping through the bridge", func() error { return ping(behind, 2*time.Second) })
	st, err := lc.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	self := func() (ip netip.Addr) {
		for _, p := range st.Peer {
			if p.HostName == "many-w" {
				return p.TailscaleIPs[0]
			}
		}
		t.Fatal("no peer")
		return
	}()
	set(true, "203.0.113.1/32")
	time.Sleep(time.Second)
	if ping(behind, 2*time.Second) == nil {
		t.Error("answers a device that is not allowed")
	}
	if err := ping(self, 5*time.Second); err != nil {
		t.Error("the computer itself does not answer:", err)
	}
	if b := m.State().Bridges; len(b) != 1 || !slices.ContainsFunc(m.links["b:s"].cnt.gate.list(), func(e ConnEntry) bool { return e.Denied }) {
		t.Error("the refusal is not in the list of connections")
	}
	set(true, st.TailscaleIPs[0].String()+"/32")
	eventually(t, "an allowed device", func() error { return ping(behind, 2*time.Second) })
}
