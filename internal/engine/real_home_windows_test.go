package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tailscale/wireguard-go/tun/netstack"

	"network-mesh/internal/config"
	"network-mesh/internal/home"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/vpn"
)

// asDevice asks 1.1.1.1 with TCP and UDP from a device that has this computer
// as its gateway.
func asDevice(tv *netstack.Net) string {
	ask := func(c net.Conn, err error, q string) string {
		if err != nil {
			return "nothing"
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		io.WriteString(c, q)
		b := make([]byte, 1500)
		n, err := c.Read(b)
		if err != nil {
			return "nothing"
		}
		return strings.TrimSpace(string(b[:min(n, 20)]))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	c, err := tv.DialContextTCPAddrPort(ctx, netip.MustParseAddrPort("1.1.1.1:80"))
	one := "nothing"
	if err == nil {
		one = ask(c, nil, "GET / HTTP/1.0\r\n\r\n")
	}
	u, err := tv.DialUDPAddrPort(netip.AddrPort{}, netip.MustParseAddrPort("1.1.1.1:53"))
	if err != nil {
		return one + " nothing"
	}
	return one + " " + ask(u, nil, dnsQuery)
}

// homeOff makes sure that a computer that shared a VPN with an earlier version
// has its internet, with its real network card as the one of the home.
func homeOff(t *testing.T) {
	lan, err := home.Find()
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(t, realLab(t))
	defer a.kill()
	is := func(when string) {
		t.Helper()
		eventually(t, when, func() error {
			if got := asProgram("tcp", "1.1.1.1:80") + " " + asProgram("udp", "1.1.1.1:53"); got != "direct direct" {
				return errors.New(got)
			}
			return nil
		})
	}
	is("at first")
	a.must("home/set", map[string]any{"home": config.Home{VPN: "wg:nm-home", Net: "if:nm-home", Iface: lan.Iface, Prefix: lan.Prefix.String(), Router: lan.Router.String()}}, nil)
	a.run("permit")
	var s home.State
	if err := a.call("home", nil, &s); err != nil || s.Supported || s.On {
		t.Errorf("%+v, %v", s, err)
	}
	for range 5 {
		is("after it was turned on")
		time.Sleep(2 * time.Second)
	}
	name := strings.ReplaceAll(lan.Iface, "'", "''")
	if got := shell("(Get-NetIPInterface -AddressFamily IPv4 -InterfaceAlias '" + name + "').Forwarding"); got != "Disabled" {
		t.Errorf("forwarding is %s", got)
	}
	// The rest of the program still gets its adapter while the home is in the plan.
	a.must("allapps", map[string]bool{"Enabled": true}, nil)
	a.run("permit")
	eventually(t, "all programs reach the networks", func() error {
		if s := a.state().AllApps; s.State != "on" {
			return fmt.Errorf("%+v", s)
		}
		return nil
	})
	is("with the networks for all programs")
	a.must("allapps", map[string]bool{"Enabled": false}, nil)
	a.must("home/set", map[string]any{"home": nil}, nil)
	a.run("permit")
	is("at the end")
}

// TestRealHome shares a VPN with a device. A tunnel stands for the network at
// home: what comes out of it are the packets of a television.
func TestRealHome(t *testing.T) {
	if !netsetup.HomeWorks {
		homeOff(t)
		return
	}
	exe := realExe(t)
	const id = "wg:nm-home"
	tv := wireguard(t, "nm-tv", "10.74.0")
	wholeVPN(t, "nm-home", "10.75.0", "")
	if _, err := vpn.Scan(exe); err != nil {
		t.Fatal(err)
	}
	set := func(id string, on bool) {
		t.Helper()
		if err := vpn.Set(exe, id, on); err != nil {
			t.Fatal(err)
		}
	}
	set("wg:nm-tv", true)
	defer vpn.Set(exe, "wg:nm-tv", false)
	set(id, true)
	defer vpn.Set(exe, id, false)

	if n, err := home.Look(); err != nil || n.IP == "" {
		t.Errorf("the network of this machine: %+v, %v", n, err)
	} else {
		t.Logf("the network of this machine: %+v", n)
	}
	// GitHub takes away a machine that it does not hear from for a minute or two,
	// so this VPN, which closes the internet, is never on for long.
	set(id, false)

	l := realLab(t)
	a := newApp(t, l)
	defer a.kill()
	is := func(when, want string) {
		t.Helper()
		got := ""
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
			if got = asDevice(tv); got == want {
				t.Logf("%s: %s", when, got)
				return
			}
		}
		t.Errorf("%s: %q, want %q", when, got, want)
	}
	never := func(when string) {
		t.Helper()
		for range 3 {
			if got := asDevice(tv); got != "nothing nothing" {
				t.Errorf("%s: %q", when, got)
			}
		}
	}
	state := func(when, want string) (s home.State) {
		t.Helper()
		eventually(t, when+": "+want, func() error {
			s = home.State{}
			if err := a.call("home", nil, &s); err != nil {
				return err
			}
			if s.Status != want {
				return fmt.Errorf("%+v", s)
			}
			return nil
		})
		return s
	}
	breathe := func() {
		t.Helper()
		set(id, false)
		never("the VPN is off for a while")
		time.Sleep(20 * time.Second)
		set(id, true)
	}
	never("at first")
	set(id, true)

	share := config.Home{VPN: id, Net: "if:nm-home", Iface: "nm-tv", Prefix: "10.74.0.1/24", Router: "10.74.0.2"}
	a.must("home/set", map[string]any{"home": share}, nil)
	state("before the administrator agreed", home.Stopped)
	never("before the administrator agreed")
	a.run("permit")
	state("a VPN that closes everything else", home.Greedy)
	never("a VPN that closes everything else")
	breathe()
	if err := vpn.Share(exe, id, true); err != nil {
		t.Fatal(err)
	}
	state("shared", home.Works)
	is("shared", "nm-home nm-home")
	if got := asProgram("tcp", "1.1.1.1:80"); got != "nm-home" {
		t.Errorf("the computer itself gets %s", got)
	}
	if s := state("shared", home.Works); len(s.Devices) != 1 || s.Devices[0] != (home.Device{IP: "10.74.0.2", Works: true}) || s.Moved || s.Numbers.Gateway != "10.74.0.1" {
		t.Errorf("%+v", s)
	}
	set(id, false)
	never("the VPN is off")
	state("the VPN is off", home.Down)
	time.Sleep(20 * time.Second)
	set(id, true)
	is("the VPN is back", "nm-home nm-home")

	// Another router in a network with the same addresses, while the adapter is
	// still there for the VPN of a program.
	away := share
	away.MAC = "02:00:00:00:00:99"
	a.must("home/set", map[string]any{"home": away}, nil)
	state("another network", home.Away)
	never("another network")
	a.must("home/set", map[string]any{"home": share}, nil)
	is("at home again", "nm-home nm-home")
	breathe()
	is("on again", "nm-home nm-home")

	a.kill()
	never("without the app")
	a.start()
	a.ready()
	is("the app is back", "nm-home nm-home")

	shell("taskkill /F /FI 'SERVICES eq NetworkMeshNet'")
	for range 6 { // Windows starts it again soon
		if got := asDevice(tv); strings.Contains(got, "direct") || strings.Contains(got, "HTTP") {
			t.Errorf("the service has crashed: %q", got)
		}
	}
	is("the service is back", "nm-home nm-home")
	breathe()
	is("still after a break", "nm-home nm-home")

	a.must("home/set", map[string]any{"home": nil}, nil)
	is("turned off", "nothing nothing")
	never("turned off")
	a.run("permit")
	never("after turning off")
	if out := shell("Get-NetAdapter -IncludeHidden | Where-Object Name -like 'tsmany*' | Format-Table Name; Get-NetIPInterface -InterfaceAlias nm-tv -AddressFamily IPv4 | Where-Object Forwarding -eq Enabled | Format-Table InterfaceAlias; netsh wfp show filters file=- | Select-String 'Network_Mesh: ' | Select-Object -First 3 | Out-String"); out != "" {
		t.Error(out)
	}
	if got := asProgram("tcp", "1.1.1.1:80"); got != "nm-home" {
		t.Errorf("after turning off the computer itself gets %s", got)
	}
	if len(netsetup.Greedy()) != 0 {
		t.Error("the VPN closed other adapters before it was given back")
	}
	if err := vpn.Share(exe, id, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the VPN is as before", func() error {
		if !slices.Contains(netsetup.Greedy(), "nm-home") {
			return errors.New("not yet")
		}
		return nil
	})
	if err := a.call("home/free", map[string]bool{"enabled": true}, nil); err != nil && !errors.Is(err, io.EOF) {
		t.Error(err)
	}
}
