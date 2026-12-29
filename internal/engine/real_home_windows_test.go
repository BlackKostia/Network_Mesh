package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	wgconn "github.com/tailscale/wireguard-go/conn"
	"github.com/tailscale/wireguard-go/device"
	"github.com/tailscale/wireguard-go/tun/netstack"
	"tailscale.com/types/key"

	"network-mesh/internal/config"
	"network-mesh/internal/home"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/vpn"
)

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
	a.must("home/set", map[string]any{"home": nil}, nil)
	a.run("permit")
	is("at the end")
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
	measure(t, "the computer itself, through the VPN", new(net.Dialer).DialContext)
	measure(t, "a device, through the app and the VPN", tv.DialContext)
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

// measure logs how fast a download is, how long an answer takes and how much
// work the app has with it. It checks nothing: the machines differ too much.
func measure(t *testing.T, who string, dial func(ctx context.Context, network, addr string) (net.Conn, error)) {
	t.Helper()
	open := func(addr string) net.Conn {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c, err := dial(ctx, "tcp", addr)
		if err != nil {
			t.Errorf("%s: %v", who, err)
			return nil
		}
		c.SetDeadline(time.Now().Add(15 * time.Second))
		return c
	}
	c := open("1.1.1.1:5002")
	if c == nil {
		return
	}
	const times = 300
	asked := time.Now()
	for i, b := 0, []byte{1}; i < times; i++ {
		if _, err := c.Write(b); err != nil {
			t.Errorf("%s: %v", who, err)
			return
		}
		if _, err := c.Read(b); err != nil {
			t.Errorf("%s: %v", who, err)
			return
		}
	}
	wait := time.Since(asked) / times // the clock of Windows takes steps
	c.Close()
	work := func() float64 {
		s, _ := strconv.ParseFloat(shell("(Get-Process network-mesh | Measure-Object CPU -Sum).Sum.ToString([Globalization.CultureInfo]::InvariantCulture)"), 64)
		return s
	}
	if c = open("1.1.1.1:5001"); c == nil {
		return
	}
	defer c.Close()
	before, begun, n := work(), time.Now(), 0
	for b := make([]byte, 256<<10); time.Since(begun) < 6*time.Second; {
		x, err := c.Read(b)
		if n += x; err != nil {
			break
		}
	}
	took := time.Since(begun).Seconds()
	c.Close()
	t.Logf("%s: %.0f Mbit/s, an answer takes %v, the app took %.1f s of the processor for %.2f GB", who, float64(n)*8/1e6/took, wait, work()-before, float64(n)/1e9)
}

// tunnelHome makes a network at home of a tunnel with two peers: a television, and
// a router that leads to 1.1.1.1.
func tunnelHome(t *testing.T, name string) (tv *netstack.Net) {
	t.Helper()
	mine, myPort := key.NewNode(), freeUDPPort(t)
	conf := fmt.Sprintf("[Interface]\nPrivateKey = %s\nListenPort = %d\nAddress = 10.74.0.1/24\nTable = off\n", b64(mine.Raw32()), myPort)
	peer := func(allowed string, addrs ...netip.Addr) *netstack.Net {
		theirs, port := key.NewNode(), freeUDPPort(t)
		tun, stack, err := netstack.CreateNetTUN(addrs, nil, 1420)
		if err != nil {
			t.Fatal(err)
		}
		dev := device.NewDevice(tun, wgconn.NewDefaultBind(), device.NewLogger(device.LogLevelError, name+" peer: "))
		t.Cleanup(dev.Close)
		if err := dev.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=%d\npublic_key=%s\nallowed_ip=0.0.0.0/0\nendpoint=127.0.0.1:%d\n",
			hexKey(theirs.Raw32()), port, hexKey(mine.Public().Raw32()), myPort)); err != nil {
			t.Fatal(err)
		}
		if err := dev.Up(); err != nil {
			t.Fatal(err)
		}
		conf += fmt.Sprintf("\n[Peer]\nPublicKey = %s\nAllowedIPs = %s\nEndpoint = 127.0.0.1:%d\nPersistentKeepalive = 5\n", b64(theirs.Public().Raw32()), allowed, port)
		return stack
	}
	tv = peer("10.74.0.2/32", netip.MustParseAddr("10.74.0.2"))
	there := netip.MustParseAddr("1.1.1.1")
	peerAnswers(t, peer("10.74.0.3/32, 1.1.1.1/32", netip.MustParseAddr("10.74.0.3"), there), there, "router")
	file := filepath.Join(t.TempDir(), name+".conf")
	if err := os.WriteFile(file, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	const dir = `C:\Program Files\WireGuard\Data\Configurations`
	if out := shell(fmt.Sprintf("New-Item -Force -ItemType Directory '%s' | Out-Null; Copy-Item '%s' '%s'", dir, file, dir)); out != "" {
		t.Fatal(out)
	}
	return tv
}

// TestRealHomeDirect lets a device through the computer without a VPN.
func TestRealHomeDirect(t *testing.T) {
	exe := realExe(t)
	const lan = "wg:nm-lan"
	tv := tunnelHome(t, "nm-lan")
	if _, err := vpn.Scan(exe); err != nil {
		t.Fatal(err)
	}
	if err := vpn.Set(exe, lan, true); err != nil {
		t.Fatal(err)
	}
	defer vpn.Set(exe, lan, false)
	eventually(t, "the computer has its network at home", func() error {
		_, err := net.InterfaceByName("nm-lan")
		return err
	})
	index := 0
	if x, err := net.InterfaceByName("nm-lan"); err == nil {
		index = x.Index
	}
	own := wayThrough(index)
	// As at home, the router is the way to everything, but this machine keeps its
	// own. A way to 1.1.1.1 alone would go past the app, and a WireGuard adapter
	// with a lower number would count as a VPN that takes everything.
	if out := shell("New-NetRoute -DestinationPrefix 0.0.0.0/0 -InterfaceAlias nm-lan -RouteMetric 9500 -PolicyStore ActiveStore | Out-Null"); out != "" {
		t.Fatal(out)
	}
	eventually(t, "the router answers the computer", func() error {
		c, err := own.Dial(context.Background(), netip.MustParseAddrPort("1.1.1.1:80"))
		if err != nil {
			return err
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		io.WriteString(c, "GET")
		b := make([]byte, 20)
		if n, _ := c.Read(b); string(b[:n]) != "router" {
			return fmt.Errorf("%q", b[:n])
		}
		return nil
	})
	measure(t, "the computer itself", func(ctx context.Context, _, addr string) (net.Conn, error) {
		return own.Dial(ctx, netip.MustParseAddrPort(addr))
	})
	// The names of sites need the hardware address of the device.
	if n, err := home.Find(); err != nil {
		t.Error(err)
	} else if mac := home.MACOf(n.Router); len(mac) != 17 {
		t.Errorf("the hardware address of %s is %q", n.Router, mac)
	}

	l := realLab(t)
	a := newApp(t, l)
	defer a.kill()
	is := func(when, want string) {
		t.Helper()
		eventually(t, when, func() error {
			if got := asDevice(tv); got != want {
				return errors.New(got)
			}
			return nil
		})
	}
	is("at first", "nothing nothing")
	a.must("home/set", map[string]any{"home": config.Home{VPN: home.Direct, Iface: "nm-lan", Prefix: "10.74.0.1/24", Router: "10.74.0.3"}}, nil)
	a.run("permit")
	var s home.State
	eventually(t, "it works", func() error {
		if err := a.call("home", nil, &s); err != nil || s.Status != home.Works {
			return fmt.Errorf("%+v, %v", s, err)
		}
		return nil
	})
	is("without a VPN", "router router")
	if err := a.call("home", nil, &s); err != nil || s.Status != home.Works || len(s.Devices) != 1 || s.Devices[0] != (home.Device{IP: "10.74.0.2", Works: true}) {
		t.Errorf("%+v, %v", s, err)
	}
	measure(t, "a device, through the app", tv.DialContext)
	a.kill()
	for range 3 {
		if got := asDevice(tv); got != "nothing nothing" {
			t.Errorf("without the app: %q", got)
		}
	}
	a.start()
	a.ready()
	is("the app is back", "router router")
	a.must("home/set", map[string]any{"home": nil}, nil)
	is("turned off", "nothing nothing")
	a.run("permit")
	if err := a.call("home/free", map[string]bool{"enabled": true}, nil); err != nil && !errors.Is(err, io.EOF) {
		t.Error(err)
	}
}
