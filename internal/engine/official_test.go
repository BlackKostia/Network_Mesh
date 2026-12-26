package engine

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"

	"network-mesh/internal/vpn"
)

func TestOfficial(t *testing.T) {
	l := newLab(t)
	lc, err := l.homePC.LocalClient()
	if err != nil {
		t.Fatal(err)
	}
	var st *ipnstate.Status
	var o *Official
	eventually(t, "the route of the router", func() error {
		if st, err = lc.Status(t.Context()); err != nil {
			return err
		}
		o = officialOf(st, &ipn.Prefs{ControlURL: l.home.url, RouteAll: true})
		if o == nil || len(o.Peers) != 1 || len(o.Peers[0].Routes) != 1 {
			return fmt.Errorf("%+v", o)
		}
		return nil
	})
	nets := []SystemNet{{Name: "eth0", IPs: []string{"192.168.1.2"}}, {Name: "tailscale0", IPs: []string{ip4(l.homePC)}}}
	o.tell(nets)
	if nets[0].Official != nil || nets[1].Official == nil {
		t.Fatalf("wrong adapter: %+v", nets)
	}
	if o.Peers[0].Name != "router" || o.Names {
		t.Errorf("%+v", o)
	}
	if o = officialOf(st, &ipn.Prefs{}); len(o.Peers[0].Routes) != 0 {
		t.Errorf("routes that are not used: %+v", o.Peers)
	}
	st.BackendState = ipn.Stopped.String()
	if officialOf(st, &ipn.Prefs{}) != nil || officialOf(nil, nil) != nil {
		t.Error("there although it is off")
	}
	officialOf(nil, nil).tell(nets)
}

// TestRealOfficial needs root, a network namespace of its own with an empty
// /run, and tailscale and tailscaled in the folder NM_TAILSCALE.
func TestRealOfficial(t *testing.T) {
	dir := os.Getenv("NM_TAILSCALE")
	if dir == "" {
		t.Skip("set NM_TAILSCALE")
	}
	l := newLab(t)
	c := exec.Command(filepath.Join(dir, "tailscaled"), "-statedir="+t.TempDir())
	c.Stderr = os.Stderr
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	eventually(t, "tailscale up", func() error {
		ctx, cancel := context.WithTimeout(t.Context(), 20e9)
		defer cancel()
		out, err := exec.CommandContext(ctx, filepath.Join(dir, "tailscale"), "up", "--login-server="+l.home.url, "--accept-routes").CombinedOutput()
		if err != nil {
			t.Logf("%s", out)
		}
		return err
	})
	m := newManager(t, l, t.TempDir())
	var peers []Peer
	eventually(t, "the devices of tailscale0", func() error {
		for _, n := range m.State().System {
			if n.Name == "tailscale0" && n.Official != nil && len(n.Official.Peers) >= 2 {
				peers = n.Official.Peers
				t.Logf("%+v", n.Official)
				return nil
			}
		}
		return errNoName
	})
	for _, p := range peers {
		if p.Name == "nas" {
			expect(t, "through tailscale0", "home-nas hi", func() (string, error) {
				return ask(through{m, "if:tailscale0"}.dial(t.Context(), "tcp", p.IPs[0], 80))
			})
			if _, err := m.Ping(t.Context(), "if:tailscale0", p.IPs[0]); err != nil {
				t.Errorf("ping: %v", err)
			}
		}
	}
	// Its switch, as on the page of networks.
	exe := realExe(t)
	find := func() vpn.VPN {
		for _, v := range vpn.Find([]string{}).VPNs {
			if v.ID == "ts:" {
				return v
			}
		}
		return vpn.VPN{}
	}
	before := find()
	if !before.On || !before.System || before.Fixed || !slices.Equal(before.Devs, []string{"tailscale0"}) {
		t.Fatalf("on: %+v", before)
	}
	for _, on := range []bool{false, true} {
		if err := vpn.Set(exe, "ts:", on); err != nil {
			t.Fatal(err)
		}
		if v := find(); v.On != on || v.Name != before.Name || !slices.Equal(v.Devs, before.Devs) {
			t.Errorf("after the switch to %v: %+v", on, v)
		}
	}
	// Another user has to ask the administrator.
	if out, err := exec.Command("setpriv", "--reuid=65534", "--clear-groups", exe, "helper", "vpn", "down", "ts:").CombinedOutput(); err == nil || !strings.Contains(string(out), "ccess denied") || !find().On {
		t.Errorf("as another user: %v %s", err, out)
	}
	if out, err := exec.Command(exe, "helper", "vpn", "down", "ts:").CombinedOutput(); err != nil || find().On {
		t.Errorf("helper: %v %s", err, out)
	}
}
