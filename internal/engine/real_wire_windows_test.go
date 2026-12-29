package engine

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"network-mesh/internal/config"
	"network-mesh/internal/home"
	"network-mesh/internal/vpn"
)

const tapctl = `C:\Program Files\OpenVPN\bin\tapctl.exe`

// plugIn makes a virtual Ethernet card and connects it to the wire. For Windows
// it is a card like any other, with hardware addresses and all.
func plugIn(t *testing.T, w *wire, name string, addr netip.Prefix) {
	t.Helper()
	if _, err := os.Stat(tapctl); err != nil {
		t.Fatal("OpenVPN with its TAP driver has to be installed: ", err)
	}
	out := shell(fmt.Sprintf("& '%s' create --hwid root\\tap0901 --name '%s'", tapctl, name))
	id := regexp.MustCompile(`\{[0-9A-Fa-f-]{36}\}`).FindString(out)
	if id == "" {
		t.Fatal(out)
	}
	t.Cleanup(func() { shell(fmt.Sprintf("& '%s' delete '%s'", tapctl, id)) })
	path, err := windows.UTF16PtrFromString(`\\.\Global\` + id + `.tap`)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_SYSTEM|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		t.Fatal(err)
	}
	const setMediaStatus = 0x22<<16 | 6<<2
	on, n := [4]byte{1}, uint32(0)
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(ev)
	o := windows.Overlapped{HEvent: ev}
	if err := windows.DeviceIoControl(h, setMediaStatus, &on[0], 4, &on[0], 4, &n, &o); err != nil && err != windows.ERROR_IO_PENDING {
		t.Fatal(err)
	}
	if err := windows.GetOverlappedResult(h, &o, &n, true); err != nil {
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(h), name)
	t.Cleanup(func() { f.Close() })
	frames := make(chan []byte, 4096)
	me := &wirePort{in: func(b []byte) {
		select {
		case frames <- b:
		default: // as on a real wire
		}
	}}
	w.join(me)
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	go func() {
		for {
			select {
			case b := <-frames:
				f.Write(b)
			case <-done:
				return
			}
		}
	}()
	go func() {
		b := make([]byte, 1<<16)
		for {
			n, err := f.Read(b)
			if err != nil {
				if err != io.EOF {
					return
				}
				continue
			}
			w.send(me, slices.Clone(b[:n]))
		}
	}()
	if out := shell(fmt.Sprintf("$ErrorActionPreference = 'Stop'; Set-NetIPInterface -InterfaceAlias '%[1]s' -AddressFamily IPv4 -Dhcp Disabled -DadTransmits 0; New-NetIPAddress -InterfaceAlias '%[1]s' -IPAddress %s -PrefixLength %d -PolicyStore ActiveStore | Out-Null", name, addr.Addr(), addr.Bits())); out != "" {
		t.Fatal(out)
	}
}

// onlyWay has the whole internet of this machine go through a router on the
// wire. The connections that GitHub has with the machine keep their way, or it
// would take the machine away.
func onlyWay(t *testing.T, name, router string) {
	t.Helper()
	out := shell(fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$old = Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Sort-Object RouteMetric | Select-Object -First 1
Get-NetTCPConnection -State Established | Where-Object { $_.RemoteAddress -match '^\d+\.' -and $_.RemoteAddress -notmatch '^(127|10)\.' } | Select-Object -ExpandProperty RemoteAddress -Unique | ForEach-Object {
  New-NetRoute -DestinationPrefix "$_/32" -InterfaceIndex $old.ifIndex -NextHop $old.NextHop -PolicyStore ActiveStore -ErrorAction SilentlyContinue | Out-Null }
New-NetRoute -DestinationPrefix 0.0.0.0/0 -InterfaceAlias '%s' -NextHop %s -RouteMetric 1 -PolicyStore ActiveStore | Out-Null
$old | Set-NetRoute -RouteMetric 5000`, name, router))
	if strings.TrimSpace(out) != "" {
		t.Fatal(out)
	}
	t.Cleanup(func() {
		shell(fmt.Sprintf("Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Where-Object InterfaceAlias -ne '%s' | Set-NetRoute -RouteMetric 0", name))
	})
}

// TestRealHomeCard is a whole home: the only way out of this machine is a network
// card, behind it are a router and the server of the VPN, and the television
// uses this machine as its gateway.
func TestRealHomeCard(t *testing.T) {
	exe := realExe(t)
	const card, id, server = "nm-card", "wg:nm-home", "198.51.100.9:51820"
	w := &wire{}
	// Windows must not tell the television about a shorter way.
	var redirects atomic.Int32
	w.join(&wirePort{in: func(b []byte) {
		if len(b) > 34 && b[12] == 8 && b[13] == 0 && b[23] == 1 && b[34] == 5 {
			redirects.Add(1)
		}
	}})
	internet := netip.MustParseAddr("1.1.1.1")
	router := newWireHost(t, w, "02:00:00:00:00:fe", "", "10.74.0.254/24", "1.1.1.1/32", "198.51.100.9/32")
	peerAnswers(t, router, internet, "router")
	tv := newWireHost(t, w, "02:00:00:00:00:02", "10.74.0.1", "10.74.0.2/24")
	plugIn(t, w, card, netip.MustParsePrefix("10.74.0.1/24"))
	from, peer := wholeVPNAt(t, "nm-home", "10.75.0", "", server)
	router.relay(t, netip.MustParseAddrPort(server), from, peer)
	if _, err := vpn.Scan(exe); err != nil {
		t.Fatal(err)
	}
	on := func(on bool) {
		t.Helper()
		if err := vpn.Set(exe, id, on); err != nil {
			t.Fatal(err)
		}
	}
	defer vpn.Set(exe, id, false)
	is := func(when, device, computer string) {
		t.Helper()
		var got string
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
			got = asDevice(tv) + ", " + asProgram("tcp", "1.1.1.1:80") + " " + asProgram("udp", "1.1.1.1:53")
			if got == device+" "+device+", "+computer+" "+computer {
				t.Logf("%s: %s", when, got)
				return
			}
		}
		t.Errorf("%s: %s, want %s, %s", when, got, device, computer)
	}
	a := newApp(t, realLab(t))
	defer a.kill()
	is("at first", "nothing", "direct")
	a.must("home/set", map[string]any{"home": config.Home{VPN: id, Net: "if:nm-home", Iface: card, Prefix: "10.74.0.1/24", Router: "10.74.0.254"}}, nil)
	a.run("permit") // it may have to download a driver
	onlyWay(t, card, "10.74.0.254")
	is("the VPN is not on yet", "nothing", "router")
	on(true)
	if err := vpn.Share(exe, id, true); err != nil {
		t.Fatal(err)
	}
	is("shared", "nm-home", "nm-home")
	measure(t, "a device, through the app and the VPN", tv.DialContext)
	is("still shared after some traffic", "nm-home", "nm-home")
	on(false)
	is("the VPN is off", "nothing", "router")
	a.must("home/free", map[string]bool{"enabled": true}, nil)
	is("free for a while", "router", "router")
	on(true)
	is("the VPN is back", "nm-home", "nm-home")
	a.kill()
	is("without the app", "nothing", "nm-home")
	a.start()
	a.ready()
	is("the app is back", "nm-home", "nm-home")
	on(false)
	a.must("home/set", map[string]any{"home": config.Home{VPN: home.Direct, Iface: card, Prefix: "10.74.0.1/24", Router: "10.74.0.254"}}, nil)
	is("without a VPN", "router", "router")
	eventually(t, "the television is in the list", func() error {
		var s home.State
		if err := a.call("home", nil, &s); err != nil || len(s.Devices) != 1 || s.Devices[0] != (home.Device{IP: "10.74.0.2", Works: true}) {
			return fmt.Errorf("%+v, %v", s, err)
		}
		return nil
	})
	const mac = "02:00:00:00:00:02"
	a.must("visits/set", VisitsInput{From: VisitsHome, Devices: []VisitDevice{{MAC: mac, Name: "TV"}}, Days: 1, Agreed: true}, nil)
	eventually(t, "names of sites", func() error {
		if c, err := tv.DialContextTCPAddrPort(t.Context(), netip.MustParseAddrPort("1.1.1.1:443")); err == nil {
			c.SetDeadline(time.Now().Add(2 * time.Second))
			tls.Client(c, &tls.Config{ServerName: "films.example"}).Handshake()
			c.Close()
		}
		asDevice(tv)
		var l VisitList
		a.must("visits/list", map[string]string{"MAC": mac}, &l)
		got := fmt.Sprintf("%+v", l)
		if !strings.Contains(got, "films.example") || !strings.Contains(got, "example.com") {
			return errors.New(got)
		}
		return nil
	})
	measure(t, "a device, without a VPN, with names", tv.DialContext)
	a.must("visits/off", struct{}{}, nil)
	if n := redirects.Load(); n != 0 {
		t.Errorf("Windows told the television %d times to go to the router by itself", n)
	}
	// A program with a way of its own, whose VPN has the whole internet too.
	on(true)
	var rule config.Program
	a.must("program/save", config.Program{Name: "curl.exe", Command: `C:\Windows\System32\curl.exe x`, Net: "if:nm-home"}, &rule)
	a.run("permit")
	is("without a VPN, but one is on for the computer", "nothing", "nm-home")
	on(false)
	is("only a rule for a program", "router", "router")
	a.must("program/remove", map[string]string{"id": rule.ID}, nil)
	a.run("permit")
	measure(t, "the computer itself", new(net.Dialer).DialContext)
	measure(t, "a device, through the computer without a VPN", tv.DialContext)
	a.must("home/set", map[string]any{"home": nil}, nil)
	a.run("permit")
	is("turned off", "nothing", "router")
	if got := shell("(Get-NetIPInterface -AddressFamily IPv4 -InterfaceAlias " + card + ").Forwarding"); got != "Disabled" {
		t.Errorf("forwarding is %s", got)
	}
}
