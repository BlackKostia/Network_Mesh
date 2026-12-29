package engine

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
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
	// os.File would not write while it waits for something to read.
	io := func(do func(o *windows.Overlapped) error) (int, error) {
		ev, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			return 0, err
		}
		defer windows.CloseHandle(ev)
		o, n := windows.Overlapped{HEvent: ev}, uint32(0)
		if err := do(&o); err != nil && err != windows.ERROR_IO_PENDING {
			return 0, err
		}
		err = windows.GetOverlappedResult(h, &o, &n, true)
		return int(n), err
	}
	var wg sync.WaitGroup
	frames := make(chan []byte, 4096)
	me := &wirePort{in: func(b []byte) {
		select {
		case frames <- b:
		default: // as on a real wire
		}
	}}
	w.join(me)
	done := make(chan struct{})
	t.Cleanup(func() {
		close(done)
		windows.CancelIoEx(h, nil)
		wg.Wait()
		windows.CloseHandle(h)
	})
	// Windows can keep a frame until a program has read what is in it, and the write
	// ends only then. A real card goes on with the next ones, or the program could
	// wait for a frame that never gets in.
	type write struct {
		o windows.Overlapped
		b []byte
	}
	writes := make([]write, 4096)
	busy := func(w *write) bool { return atomic.LoadUintptr(&w.o.Internal) == uintptr(windows.STATUS_PENDING) }
	wg.Go(func() {
		at := 0
		for {
			select {
			case b := <-frames:
				for i := 0; i < len(writes) && busy(&writes[at]); i++ {
					at = (at + 1) % len(writes)
				}
				w := &writes[at]
				if busy(w) {
					continue // no memory is left
				}
				w.o, w.b = windows.Overlapped{}, b
				if err := windows.WriteFile(h, b, nil, &w.o); err != nil && err != windows.ERROR_IO_PENDING {
					atomic.StoreUintptr(&w.o.Internal, 0)
				}
				at = (at + 1) % len(writes)
			case <-done:
				for i := 0; i < 300 && slices.ContainsFunc(writes, func(w write) bool { return busy(&w) }); i++ {
					time.Sleep(10 * time.Millisecond)
				}
				return
			}
		}
	})
	wg.Go(func() {
		b := make([]byte, 1<<16)
		for {
			n, err := io(func(o *windows.Overlapped) error { return windows.ReadFile(h, b, nil, o) })
			select {
			case <-done:
				return
			default:
			}
			if err != nil {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			w.send(me, slices.Clone(b[:n]))
		}
	})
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
	var redirects, out, in atomic.Int32
	var tvIn, tvOut, tvLarge atomic.Int32
	var lastMu sync.Mutex
	var last []string
	w.join(&wirePort{in: func(b []byte) {
		if len(b) > 42 && b[12] == 8 && b[13] == 0 && (b[23] == 17 && (b[36] == 51820>>8 && b[37] == 51820&255 || b[34] == 51820>>8 && b[35] == 51820&255) || b[23] == 1) {
			lastMu.Lock()
			last = append(last[max(0, len(last)-24):], fmt.Sprintf("%s %v>%v proto %d ports % x kind %d size %d", time.Now().Format("05.000"), net.IP(b[26:30]).String(), net.IP(b[30:34]).String(), b[23], b[34:38], b[42], len(b)))
			lastMu.Unlock()
		}
		if len(b) > 34 && b[12] == 8 && b[13] == 0 && b[23] == 1 && b[34] == 5 {
			redirects.Add(1)
		}
		if b[5] == 2 && b[0] == 2 {
			if tvIn.Add(1); len(b) > 1000 {
				tvLarge.Add(1)
			}
		}
		if b[11] == 2 && b[6] == 2 {
			tvOut.Add(1)
		}
		if len(b) > 38 && b[12] == 8 && b[13] == 0 && b[23] == 17 {
			switch at := [2]byte{51820 >> 8, 51820 & 255}; at {
			case [2]byte(b[36:38]):
				out.Add(1)
			case [2]byte(b[34:36]):
				in.Add(1)
			}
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
	var a *app
	told := false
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
		if !told {
			told = true
			t.Logf("packets of WireGuard on the card: %d out, %d in", out.Load(), in.Load())
			t.Log(shell("route print -4; Get-NetIPInterface -AddressFamily IPv4 | Format-Table ifIndex,InterfaceAlias,InterfaceMetric,Forwarding,ConnectionState | Out-String -Width 200"))
			for range 3 {
				t.Log(time.Now().Format("05.000"), relayed(), "to the television", tvIn.Load(), "large", tvLarge.Load(), "from it", tvOut.Load())
				time.Sleep(3 * time.Second)
			}
			b, _ := os.ReadFile(`C:\Windows\Temp\nm-hub.log`)
			t.Logf("the service:\n%s", b[max(0, len(b)-1500):])
			lastMu.Lock()
			t.Logf("%s now, the last ones:\n%s", time.Now().Format("05.000"), strings.Join(last, "\n"))
			lastMu.Unlock()
			var s home.State
			a.call("home", nil, &s)
			t.Logf("%+v", s)
		}
	}
	a = newApp(t, realLab(t))
	defer a.kill()
	is("at first", "nothing", "direct")
	share := config.Home{VPN: id, Net: "if:nm-home", Iface: card, Prefix: "10.74.0.1/24", Router: "10.74.0.254"}
	a.must("home/set", map[string]any{"home": share}, nil)
	a.run("permit") // it may have to download a driver
	a.must("home/set", map[string]any{"home": nil}, nil)
	onlyWay(t, card, "10.74.0.254")
	on(true)
	if err := vpn.Share(exe, id, true); err != nil {
		t.Fatal(err)
	}
	is("a VPN for the computer alone", "nothing", "nm-home")
	measure(t, "the computer through the VPN", new(net.Dialer).DialContext)
	is("still there after some traffic", "nothing", "nm-home")
	on(false)
	a.must("home/set", map[string]any{"home": share}, nil)
	is("the VPN is not on yet", "nothing", "router")
	on(true)
	is("shared", "nm-home", "nm-home")
	measure(t, "the computer, while it shares the VPN", new(net.Dialer).DialContext)
	is("shared, after some traffic of the computer", "nm-home", "nm-home")
	stats := "netstat -s -p ip; netstat -s -p tcp; netstat -s -p udp; Get-NetAdapterStatistics -IncludeHidden | Where-Object Name -match 'nm-|tsmany' | Format-List Name,Received*,Sent*,Outbound*"
	before := shell(stats)
	shell("pktmon stop; pktmon filter remove; Remove-Item C:\\w.* -ErrorAction SilentlyContinue; pktmon start --capture --comp all --pkt-size 100 --file-name C:\\w.etl")
	measure(t, "a device, through the app and the VPN", tv.DialContext)
	shell("pktmon stop")
	after := strings.Split(shell(stats), "\n")
	for i, l := range strings.Split(before, "\n") {
		if i < len(after) && after[i] != l {
			t.Logf("%s | %s", strings.TrimSpace(l), strings.TrimSpace(after[i]))
		}
	}
	t.Log(shell("pktmon etl2txt C:\\w.etl --out C:\\w.txt | Out-Null; $l = Select-String -Path C:\\w.txt -Pattern 'drop' ; @($l).Count; $l | ForEach-Object { if ($_.Line -match 'dropReason[^,]*, *\\S+') { $matches[0] } } | Group-Object | Sort-Object Count -Descending | Select-Object -First 8 Count,Name | Format-Table | Out-String -Width 200; $l | Select-Object -First 2 | ForEach-Object { $_.Line.Substring(0, [Math]::Min(330, $_.Line.Length)) }; $all = Get-Content C:\\w.txt; $n = 0; for ($i = 0; $i -lt $all.Count -and $n -lt 24; $i++) { if ($all[$i] -match 'Address resolution') { $n++; $all[$i].Substring(0, [Math]::Min(300, $all[$i].Length)); $all[$i+1] } }; '=== flow'; $n = 0; for ($i = 1; $i -lt $all.Count -and $n -lt 260; $i++) { if ($all[$i] -match '1.1.1.1.5001' -and $all[$i] -match '10.74.0.2') { $n++; ($all[$i-1] -replace '^.*::2026-12-29 ','' -replace 'PktGroupId \\d+, ','' -replace 'Microsoft-Windows-','') ; $all[$i] } }; 'sizes'; $all | Where-Object { $_ -match '1.1.1.1.5001 > 10.74.0.2' -and $_ -match 'length (\\d+)$' } | ForEach-Object { $matches[1] } | Group-Object | Sort-Object Count -Descending | Select-Object -First 12 Count,Name | Format-Table | Out-String; Get-NetNeighbor -InterfaceAlias nm-home | Format-Table | Out-String; pktmon list -a | Select-Object -First 60"))
	if asDevice(tv) != "nm-home nm-home" {
		shell("Set-NetIPInterface -InterfaceAlias tsmany1 -AddressFamily IPv4 -NlMtuBytes 1500")
		is("with a small MTU", "nm-home", "nm-home")
		measure(t, "a device with a small MTU", tv.DialContext)
	}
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
		asDevice(tv)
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
		a.must("visits/list", map[string]string{"MAC": mac, "Day": time.Now().Format("2006-01-02")}, &l)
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
