package engine

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"

	"network-mesh/internal/netbird"
	"network-mesh/internal/vpn"
)

func TestNetBirdOf(t *testing.T) {
	s := &netbird.Status{State: "Connected", IP: "100.92.0.1/16", Name: "pc.nb.example.com", Lazy: true}
	s.Management.URL = "https://nb.example.com:443"
	s.Peers.Details = []netbird.Peer{
		{Name: "tv.nb.example.com", IP: "100.92.0.4", State: "Idle"},
		{Name: "nas.nb.example.com", IP: "100.92.0.3", IPv6: "fd00::3", State: "Connected", Type: "P2P", Networks: []string{"192.168.50.0/24", "0.0.0.0/0", "*.example.com"}},
		{Name: "broken"},
	}
	o := netBirdOf(s)
	if o.Kind != "NetBird" || o.Tailnet != "nb.example.com" || o.Self != "pc.nb.example.com" || len(o.Peers) != 2 {
		t.Fatalf("%+v", o)
	}
	nas, tv := o.Peers[0], o.Peers[1]
	if nas.Name != "nas" || !nas.Online || !nas.Direct || !nas.Exit || !slices.Equal(nas.Routes, []string{"192.168.50.0/24"}) || len(nas.IPs) != 2 {
		t.Errorf("%+v", nas)
	}
	if tv.Online || !tv.Idle || tv.Routes == nil {
		t.Errorf("%+v", tv)
	}
	nets := []SystemNet{{Name: "eth0", IPs: []string{"192.168.1.2"}}, {Name: "wt0", IPs: []string{"100.92.0.1"}}}
	o.tell(nets)
	if nets[0].Official != nil || nets[1].Official != o {
		t.Errorf("wrong adapter: %+v", nets)
	}
	s.State = "Connecting"
	if netBirdOf(s) != nil {
		t.Error("there although it is not connected")
	}
}

// TestRealProvide installs the program for the kind of network in NM_PROVIDE,
// as the button in the window does. NM_REAL_EXE is the installed Network_Mesh.
// For NetBird it also stops the service and has it started again.
func TestRealProvide(t *testing.T) {
	kind, exe := os.Getenv("NM_PROVIDE"), os.Getenv("NM_REAL_EXE")
	if kind == "" {
		t.Skip("set NM_PROVIDE")
	}
	n, missing := vpn.Find(nil).Needs[kind]
	if !missing || n.Stopped || n.From == "" {
		t.Fatalf("before: %v %+v", missing, n)
	}
	provide := func() {
		if err := vpn.Provide(exe, kind); err != nil {
			t.Fatal(err)
		}
		if n, missing := vpn.Find(nil).Needs[kind]; missing {
			t.Fatalf("still missing: %+v", n)
		}
	}
	provide()
	provide() // nothing to do
	if kind != "netbird" {
		return
	}
	stop := exec.Command("sudo", "systemctl", "stop", "netbird")
	if runtime.GOOS == "windows" {
		stop = exec.Command("net", "stop", "Netbird")
	}
	if out, err := stop.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if n := vpn.Find(nil).Needs[kind]; !n.Stopped {
		t.Fatalf("not seen as stopped: %+v", n)
	}
	provide()
}

// TestRealNetBird needs NetBird's own service without a sign-in, and a
// server with one more device called "far" that greets on port 80. NM_NETBIRD
// is "<server> <setup key>", or "login" to stop at the sign-in.
func TestRealNetBird(t *testing.T) {
	server, key, _ := strings.Cut(os.Getenv("NM_NETBIRD"), " ")
	if server == "" {
		t.Skip("set NM_NETBIRD")
	}
	find := func() vpn.VPN {
		for _, v := range vpn.Find([]string{}).VPNs {
			if v.ID == "nb:" {
				return v
			}
			if v.Fixed && slices.Contains(v.Devs, "wt0") {
				t.Errorf("a second entry for the same network: %+v", v)
			}
		}
		return vpn.VPN{}
	}
	// A service that has just started says for a moment that it is connecting.
	eventually(t, "before the sign-in", func() error {
		if v := find(); v.On || !v.Login || !v.System {
			return fmt.Errorf("%+v", v)
		}
		return nil
	})
	if server == "login" {
		return
	}
	if err := vpn.JoinNetBird(server, "00000000-0000-0000-0000-000000000000"); err == nil {
		t.Error("took a wrong key")
	} else {
		t.Logf("a wrong key: %v", err)
	}
	if err := vpn.JoinNetBird(server, key); err != nil {
		t.Fatal(err)
	}
	m := newManager(t, newLab(t), t.TempDir())
	// NetBird connects to a device only when something wants to get there.
	far := func(online bool) (p Peer, err error) {
		for _, n := range m.State().System {
			if n.Official != nil && n.Official.Kind == "NetBird" {
				for _, p := range n.Official.Peers {
					if p.Name == "far" && (p.Online || !online && p.Idle) {
						return p, nil
					}
				}
			}
		}
		return p, errNoName
	}
	var p Peer
	eventually(t, "the other device", func() (err error) { p, err = far(false); return err })
	v := find()
	if !v.On || v.Login || len(v.Devs) != 1 {
		t.Fatalf("on: %+v", v)
	}
	side := "if:" + v.Devs[0]
	t.Logf("%+v %+v", v, p)
	greet := func() (string, error) { return ask(through{m, side}.dial(t.Context(), "tcp", p.IPs[0], 80)) }
	expect(t, "through NetBird", "far hi", greet)
	eventually(t, "the device to be online", func() error { _, err := far(true); return err })
	if _, err := m.Ping(t.Context(), side, p.IPs[0]); err != nil {
		t.Errorf("ping: %v", err)
	}
	exe := realExe(t)
	for _, on := range []bool{false, true} {
		if err := vpn.Set(exe, "nb:", on); err != nil {
			t.Fatal(err)
		}
		if w := find(); w.On != on || w.Login || w.Name != v.Name || !slices.Equal(w.Devs, v.Devs) {
			t.Errorf("after the switch to %v: %+v", on, w)
		}
	}
	eventually(t, "the device after the switch", func() error { _, err := far(false); return err })
	expect(t, "through NetBird again", "far hi", greet)
	if out, err := administrator(exe, "helper", "vpn", "down", "nb:").CombinedOutput(); err != nil || find().On {
		t.Errorf("helper: %v %s", err, out)
	}
	if out, err := administrator(exe, "helper", "vpn", "up", "nb:").CombinedOutput(); err == nil {
		t.Errorf("the administrator took the network over: %s", out)
	}
}

func administrator(args ...string) *exec.Cmd {
	if os.Geteuid() > 0 {
		args = append([]string{"sudo"}, args...)
	}
	return exec.Command(args[0], args[1:]...)
}
