package engine

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/netsetup"
)

// TestMac changes the network of the machine, so it runs only on request:
// NM_MAC_TEST is the path of the built program, and sudo must not ask.
func TestMac(t *testing.T) {
	exe := os.Getenv("NM_MAC_TEST")
	if exe == "" {
		t.Skip("set NM_MAC_TEST to the program")
	}
	sh := func(line string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		out, _ := exec.CommandContext(ctx, "/bin/sh", "-c", line).CombinedOutput()
		return strings.TrimSpace(string(out))
	}
	apply := func(p netsetup.Plan) {
		t.Helper()
		if err := netsetup.RequestSudo(exe, p); err != nil {
			t.Fatal(err)
		}
	}
	defer apply(netsetup.Plan{})
	// Neighbors come and go, networks do not.
	table := func() string {
		out := sh("scutil --dns | grep -v reach; ls /etc/resolver 2>/dev/null")
		for _, r := range netsetup.Routes() {
			out += fmt.Sprintln(r)
		}
		return out
	}
	kernel := func(when string) {
		t.Logf("%s:\n%s", when, sh("netstat -rnf inet | grep -v '^[0-9.]* *[0-9a-f:]* *UHL'"))
	}
	before := table()
	t.Log(before)
	kernel("before")
	if len(netsetup.Routes()) == 0 {
		t.Error("no routes")
	}

	l := newLab(t)
	m := newManager(t, l, t.TempDir())
	waitOn(t, m, 2, "w", "h")
	dial := func(network, addr string) func() (string, error) {
		return func() (string, error) { return ask(net.DialTimeout(network, addr, 5*time.Second)) }
	}

	// Low ports work without the administrator, only where they should.
	if os.Geteuid() == 0 {
		t.Error("run as an ordinary user")
	}
	var lan sysAddr
	for _, a := range systemAddrs() {
		if a.prefix.Addr().Is4() && strings.HasPrefix(a.iface, "en") {
			lan = a
		}
	}
	update(t, m, func(c *config.Config) {
		c.Bridges = []config.Bridge{
			{ID: "low", Kind: "port", From: config.SystemPrefix + lan.iface, To: "h", Proto: "tcp", ListenPort: 81, TargetHost: "nas", TargetPort: 80, Enabled: true},
			{ID: "all", Kind: "port", From: config.SystemAny, To: "w", Proto: "tcp", ListenPort: 82, TargetHost: "server", TargetPort: 80, Enabled: true},
			{ID: "udp", Kind: "port", From: config.SystemAny, To: "h", Proto: "udp", ListenPort: 83, TargetHost: "nas", TargetPort: 53, Enabled: true},
		}
	})
	for _, id := range []string{"low", "all", "udp"} {
		expect(t, "bridge "+id, "on ", func() (string, error) { return bridgeState(m, id), nil })
	}
	if m.State().Net.Pending {
		t.Error("low ports ask for the administrator")
	}
	ip := lan.prefix.Addr().String()
	t.Logf("%s has %s; connections from this computer to it use lo0", lan.iface, ip)
	expect(t, "all, on loopback", "work-server hi", dial("tcp", "127.0.0.1:82"))
	expect(t, "all, on the LAN address", "work-server hi", dial("tcp", ip+":82"))
	expect(t, "udp on loopback", "udp hi", dial("udp", "127.0.0.1:83"))
	expect(t, "udp on the LAN address", "udp hi", dial("udp", ip+":83"))
	if got, err := dial("tcp", "127.0.0.1:81")(); err == nil {
		t.Errorf("a port of one interface answers on another: %q", got)
	}
	got, err := dial("tcp", ip+":81")()
	t.Logf("own address of the interface: %q %v", got, err)
	t.Log(sh("lsof -nP -a -p " + fmt.Sprint(os.Getpid()) + " -i | grep -E ':8[123]( |$)'"))

	// One program through one network, and one adapter whatever the routes say.
	update(t, m, func(c *config.Config) {
		c.Programs = []config.Program{{ID: "p", Name: "p", Command: "true", Net: "h"}}
	})
	if proxy, err := m.proxyFor("p"); err != nil {
		t.Error(err)
	} else if out := sh("curl -sS -m8 --http0.9 -x socks5h://" + proxy + " http://nas"); !strings.Contains(out, "home-nas") {
		t.Error(out)
	} else {
		t.Logf("a program's proxy: %q", out)
	}
	for iface, want := range map[string]bool{lan.iface: true, "lo0": false} {
		c, err := dialThrough(t.Context(), iface, "tcp", netip.MustParseAddrPort("1.1.1.1:443"))
		if (err == nil) != want {
			t.Errorf("through %s: %v", iface, err)
		}
		if err == nil {
			c.Close()
		}
	}
	t.Logf("default routes: %v, name servers: %v, conflicts: %+v", netsetup.Defaults(), netsetup.DNSOf(lan.iface), m.State().Conflicts)

	if err := m.Update(func(c *config.Config) error {
		c.Bridges = []config.Bridge{{ID: "x", Kind: "device", From: config.SystemPrefix + lan.iface, To: "h", TargetHost: "nas", Enabled: true}}
		return nil
	}); err == nil || !strings.Contains(err.Error(), "bridge_only_this") {
		t.Errorf("a bridge that cannot work: %v", err)
	}

	update(t, m, func(c *config.Config) {
		c.Bridges = []config.Bridge{
			{ID: "nas", Kind: "device", From: config.SystemAny, To: "h", TargetHost: "nas", Enabled: true},
			{ID: "net", Kind: "subnet", From: config.SystemAny, To: "h", Subnets: []string{homeLAN}, Enabled: true},
		}
	})
	if err := m.SetAllApps(true, false); err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", m.State().Net.Plan)
	apply(m.State().Net.Plan)
	m.Refresh()
	expect(t, "bridge", "on ", func() (string, error) { return bridgeState(m, "nas"), nil })
	expect(t, "names", "on ok ", func() (string, error) {
		s := m.State().AllApps
		return s.State + " " + s.Names + " " + s.Error, nil
	})
	nas := m.Config().Bridges[0].VirtualIP
	works := func() {
		t.Helper()
		expect(t, "bridge to a device", "home-nas hi", dial("tcp", nas+":80"))
		expect(t, "subnet", "lan-10.77.0.8:22 hi", dial("tcp", "10.77.0.8:22"))
		expect(t, "full name", "home-nas hi", dial("tcp", "nas.home-net.ts.net:80"))
		expect(t, "another port", "home-nas-81 hi", dial("tcp", "nas.home.tsm:81"))
		expect(t, "short name", "work-server hi", dial("tcp", "server:80"))
		expect(t, "behind a router", "lan-10.77.0.8:22 hi", dial("tcp", "10.77.0.8.home.tsm:22"))
		expect(t, "udp", "udp hi", dial("udp", "nas.home-net.ts.net:53"))
	}
	works()
	// Programs of the system, which do not share this process.
	if out := sh("ping -c1 -t5 nas; echo; dscacheutil -q host -a name nas.home-net.ts.net; (echo; sleep 1) | nc -w3 nas 80"); !strings.Contains(out, " 0.0% packet loss") || !strings.Contains(out, "home-nas") {
		t.Error(out)
	} else {
		t.Log(out)
	}
	kernel("with the adapter")
	t.Log(sh("ifconfig " + netsetup.Device + "; head /etc/resolver/*; ls -l /var/run/network-mesh-net.sock"))
	if out := sh("curl -sS -m10 -o /dev/null -w '%{http_code}' https://github.com"); out != "200" {
		t.Errorf("the internet: %s", out)
	}
	if c := netsetup.Counters([]string{netsetup.Device, lan.iface, "lo0"}); len(c) != 3 || c[0].In == 0 || !c[0].Tunnel || c[1].In == 0 || c[1].Tunnel {
		t.Errorf("counters: %+v", c)
	} else {
		t.Logf("counters: %+v", c)
	}

	// A new plan replaces the adapter under the running program.
	update(t, m, func(c *config.Config) { c.Bridges = c.Bridges[:1] })
	apply(m.State().Net.Plan)
	m.Refresh()
	expect(t, "adapter replaced", "home-nas hi", dial("tcp", nas+":80"))
	if _, err := dial("tcp", "10.77.0.8:22")(); err == nil {
		t.Error("the subnet is still there")
	}

	// The daemon is not somebody's way to the adapter.
	if out := sh("sudo -u nobody nc -U -w2 /var/run/network-mesh-net.sock </dev/null; echo $?"); out == "0" {
		t.Error("another user can open the adapter")
	}
	if out := sh("stat -f '%Su %Sp' /Library/PrivilegedHelperTools/com.blackkostia.networkmesh.net '/Library/Application Support/Network_Mesh/net.json' /Library/LaunchDaemons/com.blackkostia.networkmesh.net.plist"); strings.Count(out, "root -rw") != 3 {
		t.Error(out)
	}

	m.Close()
	kernel("closed")
	eventually(t, "nothing is left after the program ends", func() error {
		if _, err := net.InterfaceByName(netsetup.Device); err == nil {
			return fmt.Errorf("the adapter is still there")
		}
		if now := table(); now != before {
			return fmt.Errorf("now:\n%s", now)
		}
		return nil
	})
	apply(netsetup.Plan{})
	for _, f := range []string{"/Library/PrivilegedHelperTools/com.blackkostia.networkmesh.net", "/Library/LaunchDaemons/com.blackkostia.networkmesh.net.plist"} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("%s is left", filepath.Base(f))
		}
	}
}
