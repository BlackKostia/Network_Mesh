package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"tailscale-many/internal/config"
	"tailscale-many/internal/netsetup"
)

func localGreeter(t *testing.T, addr, who string) uint16 {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go greet(c, who)
		}
	}()
	return uint16(ln.Addr().(*net.TCPAddr).Port)
}

func bridgeState(m *Manager, id string) string {
	for _, b := range m.State().Bridges {
		if b.ID == id {
			return b.State + " " + b.Error
		}
	}
	return "none"
}

func TestSystemBridges(t *testing.T) {
	nets := systemNets()
	if len(nets) == 0 {
		t.Skip("no network interface")
	}
	lan := nets[0]
	l := newLab(t)
	m := newManager(t, l, t.TempDir())
	waitOn(t, m, 2, "w", "h")
	self := m.State().Profiles[0].IPs[0]
	fromWork := func(addr string) func() (string, error) {
		return func() (string, error) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			return ask(l.workPC.Dial(ctx, "tcp", addr))
		}
	}
	local := localGreeter(t, "127.0.0.1:0", "local")
	onLAN := localGreeter(t, lan.IPs[0]+":0", "lan")
	in, in2, inUDP := freePort(t), freePort(t), freePort(t)
	proxy := m.Config().Settings.ProxyPort
	port := func(id, from, to string, listen uint16, host string, target uint16) config.Bridge {
		return config.Bridge{ID: id, Kind: "port", From: from, To: to, Proto: "tcp", ListenPort: listen, TargetHost: host, TargetPort: target, Enabled: true}
	}
	udp := port("udp", config.SystemAny, "h", inUDP, "nas", 53)
	udp.Proto = "udp"
	update(t, m, func(c *config.Config) {
		c.Bridges = []config.Bridge{
			port("any", "w", config.SystemAny, 1000, "localhost", local),
			port("lan", "w", lan.ID, 1001, lan.IPs[0], onLAN),
			port("wrong", "w", lan.ID, 1002, "127.0.0.1", local),
			port("proxy", "w", config.SystemAny, 1003, "127.0.0.1", proxy),
			port("in", lan.ID, "h", in, "nas", 80),
			port("sys", lan.ID, config.SystemAny, in2, "localhost", local),
			port("gone", "if:nosuch0", "h", 5000, "nas", 80),
			udp,
			{ID: "net", Kind: "subnet", From: "w", To: lan.ID, Subnets: lan.Subnets[:1], Enabled: true},
		}
	})
	expect(t, "tailnet to this computer", "local hi", fromWork(self+":1000"))
	expect(t, "tailnet to LAN", "lan hi", fromWork(self+":1001"))
	expect(t, "LAN to tailnet", "home-nas hi", func() (string, error) {
		return ask(net.Dial("tcp", net.JoinHostPort(lan.IPs[0], fmt.Sprint(in))))
	})
	expect(t, "LAN to this computer", "local hi", func() (string, error) {
		return ask(net.Dial("tcp", net.JoinHostPort(lan.IPs[0], fmt.Sprint(in2))))
	})
	for _, ip := range []string{"127.0.0.1", lan.IPs[0]} {
		expect(t, "UDP from "+ip, "udp hi", func() (string, error) { return ask(net.Dial("udp", net.JoinHostPort(ip, fmt.Sprint(inUDP)))) })
	}
	if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", in), time.Second); err == nil {
		c.Close()
		t.Error("a bridge from one interface listens on others too")
	}
	for what, addr := range map[string]string{"an address outside the interface": ":1002", "the app's own proxy": ":1003"} {
		if got, err := fromWork(self + addr)(); err == nil {
			t.Errorf("reached %s: %q", what, got)
		}
	}
	if s := bridgeState(m, "gone"); s != "waiting " {
		t.Errorf("bridge from a missing interface is %q", s)
	}
	expect(t, "LAN subnet asks for approval", "approval ", func() (string, error) { return bridgeState(m, "net"), nil })
}

// TestVirtualAdapter changes the network of the machine, so it runs only on
// request and as root.
func TestVirtualAdapter(t *testing.T) {
	if os.Getenv("TSMANY_NET_TEST") == "" || os.Geteuid() != 0 {
		t.Skip("set TSMANY_NET_TEST=1 and run as root")
	}
	apply := func(p netsetup.Plan) {
		t.Helper()
		b, _ := json.Marshal(p)
		if err := netsetup.Helper(bytes.NewReader(b)); err != nil {
			t.Fatal(err)
		}
	}
	defer apply(netsetup.Plan{})
	l := newLab(t)
	m := newManager(t, l, t.TempDir())
	waitOn(t, m, 2, "w", "h")
	update(t, m, func(c *config.Config) {
		c.Bridges = []config.Bridge{
			{ID: "nas", Kind: "device", From: config.SystemAny, To: "h", TargetHost: "nas", Enabled: true},
			{ID: "srv", Kind: "device", From: config.SystemAny, To: "w", TargetHost: "server", Enabled: true},
			{ID: "net", Kind: "subnet", From: config.SystemAny, To: "h", Subnets: []string{homeLAN}, Enabled: true},
		}
	})
	if s := bridgeState(m, "nas"); s != "permit " || !m.State().Net.Pending {
		t.Fatalf("state is %q before the administrator agreed", s)
	}
	apply(m.State().Net.Plan)
	m.Refresh()
	expect(t, "ready", "on ", func() (string, error) { return bridgeState(m, "nas"), nil })
	if m.State().Net.Pending {
		t.Error("still pending")
	}
	nas, srv := m.Config().Bridges[0].VirtualIP, m.Config().Bridges[1].VirtualIP
	dial := func(network, addr string) func() (string, error) {
		return func() (string, error) { return ask(net.DialTimeout(network, addr, 5*time.Second)) }
	}
	expect(t, "tcp", "home-nas hi", dial("tcp", nas+":80"))
	expect(t, "another port", "home-nas-81 hi", dial("tcp", nas+":81"))
	expect(t, "another device", "work-server hi", dial("tcp", srv+":80"))
	expect(t, "udp", "udp hi", dial("udp", nas+":53"))
	expect(t, "subnet", "lan-10.77.0.8:22 hi", dial("tcp", "10.77.0.8:22"))
	if _, err := dial("tcp", nas+":9")(); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("closed port: %v", err)
	}
	if _, err := dial("tcp", netip.MustParsePrefix(m.Config().Settings.VirtualNet).Addr().String()[:len("10.213.77.")]+"99:80")(); err == nil {
		t.Error("an unassigned address answers")
	}
	if _, err := exec.LookPath("ping"); err == nil {
		if out, err := exec.Command("ping", "-c1", "-W5", nas).CombinedOutput(); err != nil {
			t.Errorf("ping: %s", out)
		}
	}
	if ln, err := l.homePC.Listen("tcp", ":7000"); err == nil { // throughput and integrity
		go func() {
			c, err := ln.Accept()
			if err == nil {
				c.Write(bytes.Repeat([]byte("0123456789abcdef"), 1<<20))
				c.Close()
			}
		}()
		c, err := net.Dial("tcp", nas+":7000")
		if err != nil {
			t.Fatal(err)
		}
		start, n, b := time.Now(), 0, make([]byte, 65536)
		for {
			k, err := c.Read(b)
			n += k
			if err != nil {
				break
			}
		}
		if n != 16<<20 {
			t.Errorf("got %d bytes", n)
		}
		t.Logf("16 MiB in %v", time.Since(start))
	}

	update(t, m, func(c *config.Config) { c.Bridges = c.Bridges[:1] })
	if !m.State().Net.Pending {
		t.Error("removing a subnet must ask to remove its route")
	}
	apply(m.State().Net.Plan)
	m.Refresh()
	expect(t, "adapter replaced", "home-nas hi", dial("tcp", nas+":80"))
	if m.Config().Bridges[0].VirtualIP != nas {
		t.Error("the address changed")
	}
}
