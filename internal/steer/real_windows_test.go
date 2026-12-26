package steer

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/tailscale/go-winio"
	wgconn "github.com/tailscale/wireguard-go/conn"
	"github.com/tailscale/wireguard-go/device"
	"github.com/tailscale/wireguard-go/tun/netstack"
	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wintun"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
	"tailscale.com/types/key"
)

// The test changes the network of the computer it runs on. So it only runs on
// machines that are thrown away afterwards, with NM_REAL_STEER set. Copies of
// its own file play the programs that have rules.

func TestMain(m *testing.M) {
	if do := os.Getenv("NM_STEER_DO"); do != "" {
		for _, line := range strings.Split(do, ";") {
			fmt.Println(act(strings.Fields(line)))
		}
		return
	}
	os.Exit(m.Run())
}

const query = "\x12\x34\x01\x00\x00\x01\x00\x00\x00\x00\x00\x00\x07example\x03com\x00\x00\x01\x00\x01"

func ask(c net.Conn, network string) string {
	c.SetDeadline(time.Now().Add(3 * time.Second))
	q := "GET / HTTP/1.0\r\nHost: one.one.one.one\r\n\r\n"
	if network == "udp" {
		q = query
	}
	if _, err := io.WriteString(c, q); err != nil {
		return "error " + err.Error()
	}
	b := make([]byte, 1500)
	n, err := c.Read(b)
	if err != nil {
		return "error " + err.Error()
	}
	switch s := string(b[:n]); {
	case strings.HasPrefix(s, "vpn"):
		return s
	case strings.HasPrefix(s, "HTTP") || strings.HasPrefix(s, "\x12\x34"):
		return "direct"
	default:
		return fmt.Sprintf("odd %q", s[:min(20, n)])
	}
}

func act(a []string) string {
	switch a[0] {
	case "tcp", "udp":
		c, err := net.DialTimeout(a[0], a[1], 6*time.Second)
		if err != nil {
			return "error " + err.Error()
		}
		defer c.Close()
		return ask(c, a[0])
	case "many": // short connections one after another
		seen := map[string]int{}
		for range 200 {
			seen[act([]string{a[1], a[2]})]++
		}
		return fmt.Sprint(seen)
	case "shoot": // the process is gone before anybody can ask who it was
		c, err := net.Dial("udp", a[1])
		if err != nil {
			return "error " + err.Error()
		}
		io.WriteString(c, query)
		return "sent"
	case "hold": // a connection from before the rule
		c, err := net.DialTimeout("tcp", a[1], 6*time.Second)
		if err != nil {
			return "error " + err.Error()
		}
		os.WriteFile(a[2], nil, 0o600)
		time.Sleep(8 * time.Second)
		return ask(c, "tcp")
	case "flood":
		c, err := net.Dial("tcp", a[1])
		if err != nil {
			return "error " + err.Error()
		}
		start := time.Now()
		n, _ := io.Copy(io.Discard, c)
		return fmt.Sprintf("%d MB/s", int(float64(n)/1e6/time.Since(start).Seconds()))
	case "name":
		ips, err := net.LookupHost(a[1])
		if err != nil {
			return "error " + err.Error()
		}
		return ips[0]
	}
	return "?"
}

func ps(t *testing.T, line string) string {
	t.Helper()
	out, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", line).CombinedOutput()
	if err != nil {
		return strings.TrimSpace(string(out)) + " [" + err.Error() + "]"
	}
	return strings.TrimSpace(string(out))
}

// far is the other end of a VPN. It answers for well-known addresses, so that
// an answer shows which way a connection went.
func far(t *testing.T, name, network, table, allowed string) (conf string) {
	t.Helper()
	mine, theirs := key.NewNode(), key.NewNode()
	ips := []netip.Addr{netip.MustParseAddr(network + ".2"), netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("2606:4700:4700::1111")}
	tun, stack, err := netstack.CreateNetTUN(ips, nil, 1420)
	if err != nil {
		t.Fatal(err)
	}
	port := func() int {
		c, err := net.ListenPacket("udp", ":0")
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		return c.LocalAddr().(*net.UDPAddr).Port
	}
	myPort, theirPort := port(), port()
	dev := device.NewDevice(tun, wgconn.NewDefaultBind(), device.NewLogger(device.LogLevelError, name+" peer: "))
	t.Cleanup(dev.Close)
	hx := func(b [32]byte) string { return hex.EncodeToString(b[:]) }
	b64 := func(b [32]byte) string { return base64.StdEncoding.EncodeToString(b[:]) }
	if err := dev.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=%d\npublic_key=%s\nallowed_ip=0.0.0.0/0\nallowed_ip=::/0\nendpoint=127.0.0.1:%d\n", hx(theirs.Raw32()), theirPort, hx(mine.Public().Raw32()), myPort)); err != nil {
		t.Fatal(err)
	}
	if err := dev.Up(); err != nil {
		t.Fatal(err)
	}
	for _, ip := range ips {
		ln, err := stack.ListenTCPAddrPort(netip.AddrPortFrom(ip, 80))
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func() {
					defer c.Close()
					c.Read(make([]byte, 1000))
					io.WriteString(c, name)
				}()
			}
		}()
		pc, err := stack.ListenUDPAddrPort(netip.AddrPortFrom(ip, 53))
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			b := make([]byte, 2000)
			for {
				_, from, err := pc.ReadFrom(b)
				if err != nil {
					return
				}
				pc.WriteTo([]byte(name), from)
			}
		}()
	}
	v6 := map[string]string{"10.66.0": "fd66::1/64", "10.67.0": "fd67::1/64"}[network]
	text := fmt.Sprintf("[Interface]\nPrivateKey = %s\nListenPort = %d\nAddress = %s.1/24, %s\n%s\n[Peer]\nPublicKey = %s\nAllowedIPs = %s\nEndpoint = 127.0.0.1:%d\nPersistentKeepalive = 5\n",
		b64(mine.Raw32()), myPort, network, v6, table, b64(theirs.Public().Raw32()), allowed, theirPort)
	conf = filepath.Join(t.TempDir(), name+".conf")
	if err := os.WriteFile(conf, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return conf
}

const wg = `C:\Program Files\WireGuard\wireguard.exe`

func up(t *testing.T, conf string, routes bool) {
	t.Helper()
	name := strings.TrimSuffix(filepath.Base(conf), ".conf")
	if out, err := exec.Command(wg, "/installtunnelservice", conf).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v %s", name, err, out)
	}
	t.Cleanup(func() { down(name) })
	var i *net.Interface
	for range 60 {
		var err error
		if i, err = net.InterfaceByName(name); err == nil {
			if a, _ := i.Addrs(); len(a) >= 2 {
				break
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	if i == nil {
		t.Fatal(name, "did not come up")
	}
	if !routes {
		return
	}
	luid, err := winipcfg.LUIDFromIndex(uint32(i.Index))
	if err != nil {
		t.Fatal(err)
	}
	// A way out that nobody takes by itself, but which a bound socket needs.
	for _, p := range []string{"0.0.0.0/0", "::/0"} {
		p := netip.MustParsePrefix(p)
		zero := netip.IPv4Unspecified()
		if p.Addr().Is6() {
			zero = netip.IPv6Unspecified()
		}
		if err := luid.AddRoute(p, zero, 9000); err != nil {
			t.Fatalf("%s: route %v: %v", name, p, err)
		}
	}
}

func down(name string) {
	exec.Command(wg, "/uninstalltunnelservice", name).Run()
	for range 60 {
		if _, err := net.InterfaceByName(name); err != nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func bind(iface string) func(network, addr string, rc syscall.RawConn) error {
	return func(network, _ string, rc syscall.RawConn) (err error) {
		i, err := net.InterfaceByName(iface)
		if err != nil {
			return err
		}
		cerr := rc.Control(func(fd uintptr) {
			if strings.HasSuffix(network, "4") {
				var b [4]byte
				binary.BigEndian.PutUint32(b[:], uint32(i.Index))
				err = windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IP, 31, int(binary.NativeEndian.Uint32(b[:])))
			} else {
				err = windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IPV6, 31, i.Index)
			}
		})
		return errors.Join(cerr, err)
	}
}

func through(iface string) *Way {
	return &Way{
		Dial: func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
			d := net.Dialer{Control: bind(iface)}
			return d.DialContext(ctx, "tcp", dst.String())
		},
		Listen: func(dst netip.AddrPort) (net.PacketConn, error) {
			l := net.ListenConfig{Control: bind(iface)}
			network := "udp4"
			if dst.Addr().Is6() {
				network = "udp6"
			}
			return l.ListenPacket(context.Background(), network, ":0")
		},
	}
}

type tunnel struct {
	wintun.Session
	quit chan struct{}
	once sync.Once
	mu   sync.RWMutex
	off  bool
}

func (s *tunnel) Read(b []byte) (int, error) {
	for {
		select {
		case <-s.quit:
			return 0, io.EOF
		default:
		}
		p, err := s.ReceivePacket()
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			windows.WaitForSingleObject(s.ReadWaitEvent(), 250)
			continue
		}
		if err != nil {
			return 0, err
		}
		n := copy(b, p)
		s.ReleaseReceivePacket(p)
		return n, nil
	}
}

func (s *tunnel) Write(b []byte) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.off {
		return 0, io.EOF
	}
	p, err := s.AllocateSendPacket(len(b))
	if err != nil {
		return 0, err
	}
	copy(p, b)
	s.SendPacket(p)
	return len(b), nil
}

func (s *tunnel) Close() error {
	s.once.Do(func() { close(s.quit); s.mu.Lock(); s.off = true; s.mu.Unlock() })
	return nil
}

// byPipe carries the packets through a named pipe, as from a service.
func byPipe(t *testing.T, tun io.ReadWriteCloser) io.ReadWriteCloser {
	const name = `\\.\pipe\NetworkMeshSteerProbe`
	ln, err := winio.ListenPipe(name, &winio.PipeConfig{InputBufferSize: 1 << 20, OutputBufferSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	came := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			t.Error(err)
		}
		came <- c
	}()
	c, err := winio.DialPipe(name, nil)
	if err != nil {
		t.Fatal(err)
	}
	far := <-came
	ln.Close()
	carry := func(w io.Writer, r io.Reader) {
		b := make([]byte, 1<<16)
		for {
			n, err := r.Read(b)
			if err != nil {
				break
			}
			w.Write(b[:n])
		}
		tun.Close()
		far.Close()
	}
	there := &framed{Conn: far, r: bufio.NewReaderSize(far, 1<<20)}
	go carry(there, tun)
	go carry(tun, there)
	return &framed{Conn: c, r: bufio.NewReaderSize(c, 1<<20)}
}

type framed struct {
	net.Conn
	r *bufio.Reader
	b []byte
}

func (f *framed) Read(p []byte) (int, error) {
	var h [2]byte
	if _, err := io.ReadFull(f.r, h[:]); err != nil {
		return 0, err
	}
	return io.ReadFull(f.r, p[:binary.BigEndian.Uint16(h[:])])
}

func (f *framed) Write(p []byte) (int, error) {
	f.b = append(binary.BigEndian.AppendUint16(f.b[:0], uint16(len(p))), p...)
	return f.Conn.Write(f.b)
}

func TestRealSteer(t *testing.T) {
	if os.Getenv("NM_REAL_STEER") == "" {
		t.Skip("NM_REAL_STEER is not set")
	}
	self, _ := os.Executable()
	image, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := `C:\steer`
	os.MkdirAll(dir, 0o755)
	file := func(who string) string { return filepath.Join(dir, who+".exe") }
	for _, who := range []string{"a", "b", "other"} {
		if err := os.WriteFile(file(who), image, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	run := func(who, do string) string {
		c := exec.Command(file(who))
		c.Env = append(os.Environ(), "NM_STEER_DO="+do)
		out, err := c.CombinedOutput()
		if err != nil {
			return err.Error() + string(out)
		}
		return strings.TrimSpace(string(out))
	}
	const tcp4, udp4, tcp6, udp6 = "tcp 1.1.1.1:80", "udp 1.1.1.1:53", "tcp [2606:4700:4700::1111]:80", "udp [2606:4700:4700::1111]:53"
	const all = tcp4 + ";" + udp4 + ";" + tcp6 + ";" + udp6
	// want has one word per question; "error" accepts every failure.
	check := func(what, who, do, want string) {
		t.Helper()
		start := time.Now()
		got := strings.Split(strings.ReplaceAll(run(who, do), "\r", ""), "\n")
		for i, w := range strings.Fields(want) {
			g := ""
			if i < len(got) {
				g = got[i]
			}
			mark := "ok  "
			if w != "any" && g != w && !(w == "error" && strings.HasPrefix(g, "error")) {
				mark = "FAIL"
				t.Fail()
			}
			t.Logf("%s %s | %s: %s -> %s (want %s)", mark, what, who, strings.Split(do, ";")[i], g, w)
		}
		t.Logf("     took %v", time.Since(start).Round(10*time.Millisecond))
	}
	phys := strings.TrimSpace(ps(t, "(Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Sort-Object RouteMetric | Select-Object -First 1).InterfaceAlias"))
	t.Log("usual way:", phys)
	speed := func(what string) {
		out, _ := exec.Command("curl.exe", "-sS", "-o", "NUL", "--max-time", "30", "-w", "%{speed_download} %{size_download}", "https://dl.google.com/go/go1.25.0.windows-amd64.zip").CombinedOutput()
		t.Logf("speed %s: %s B/s", what, out)
	}
	check("nothing is on", "a", all, "direct direct any any")
	speed("without the adapter")

	// Two VPNs that take nothing by themselves.
	const whole = "0.0.0.0/0, ::/0"
	up(t, far(t, "vpnA", "10.66.0", "Table = off", whole), true)
	up(t, far(t, "vpnB", "10.67.0", "Table = off", whole), true)
	check("two VPNs, no rules", "a", all, "direct direct any any")

	held := make(chan string)
	os.Remove(`C:\steer\held`)
	go func() { held <- run("a", "hold 1.1.1.1:80 C:\\steer\\held") }()
	for range 40 {
		if _, err := os.Stat(`C:\steer\held`); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	piped := false
	flood, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := flood.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				b := make([]byte, 256<<10)
				for range 4000 {
					if _, err := c.Write(b); err != nil {
						return
					}
				}
			}()
		}
	}()
	var mu sync.Mutex
	unknown, names := map[string]int{}, map[string]int{}
	pick := func(network string, src, dst netip.AddrPort) *Way {
		pid := Owner(network, src, dst)
		path := Path(pid)
		mu.Lock()
		if pid == 0 {
			unknown[network+" "+dst.String()]++
		}
		if dst.Port() == 53 && dst.Addr() != netip.MustParseAddr("1.1.1.1") {
			names[fmt.Sprintf("%s asks %v", filepath.Base(path), dst)]++
		}
		mu.Unlock()
		switch filepath.Base(path) {
		case "a.exe":
			return through("vpnA")
		case "b.exe":
			return through("vpnB")
		}
		if pid == 0 {
			return nil
		}
		if dst.Addr() == netip.MustParseAddr("198.51.100.7") {
			return &Way{Dial: func(ctx context.Context, _ netip.AddrPort) (net.Conn, error) {
				return net.Dial("tcp", flood.Addr().String())
			}}
		}
		return through(phys)
	}
	start := func() (stop func()) {
		id := windows.GUID{Data1: 0x6f1d4a52, Data2: 0x90c3, Data3: 0x4b7e, Data4: [8]byte{1, 2, 3, 4, 5, 6, 7, 8}}
		ad, err := wintun.CreateAdapter("steer0", "Network_Mesh", &id)
		if err != nil {
			t.Fatal(err)
		}
		luid := winipcfg.LUID(ad.LUID())
		for _, x := range []struct {
			family winipcfg.AddressFamily
			addr   string
			routes []string
		}{
			// More specific than the halves that VPNs use.
			{windows.AF_INET, "10.213.99.1/24", []string{"0.0.0.0/2", "64.0.0.0/2", "128.0.0.0/2", "192.0.0.0/2"}},
			{windows.AF_INET6, "fd21:3799::1/64", []string{"::/2", "2000::/3"}},
		} {
			if err := luid.SetIPAddressesForFamily(x.family, []netip.Prefix{netip.MustParsePrefix(x.addr)}); err != nil {
				t.Fatal(err)
			}
			var row *winipcfg.MibIPInterfaceRow
			for range 20 {
				if row, err = luid.IPInterface(x.family); err == nil {
					break
				}
				time.Sleep(200 * time.Millisecond)
			}
			row.NLMTU, row.UseAutomaticMetric, row.Metric, row.SitePrefixLength = 9000, false, 1, 0
			if err := row.Set(); err != nil {
				t.Fatal(err)
			}
			for _, r := range x.routes {
				p := netip.MustParsePrefix(r)
				zero := netip.IPv4Unspecified()
				if p.Addr().Is6() {
					zero = netip.IPv6Unspecified()
				}
				if err := luid.AddRoute(p, zero, 0); err != nil {
					t.Fatal(r, err)
				}
			}
		}
		if err := Guard([]Guarded{{[]string{file("a"), file("b"), `C:\steer\gone.exe`}, []uint64{uint64(luid)}}}); err != nil {
			t.Fatal("guard: ", err)
		}
		session, err := ad.StartSession(1 << 23)
		if err != nil {
			t.Fatal(err)
		}
		tun := &tunnel{Session: session, quit: make(chan struct{})}
		var use io.ReadWriteCloser = tun
		if piped {
			use = byPipe(t, tun)
		}
		s, err := New(use, 9000, pick, nil)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(4 * time.Second) // Windows checks the new addresses first
		return func() {
			s.Close()
			time.Sleep(500 * time.Millisecond)
			session.End()
			ad.Close()
			time.Sleep(2 * time.Second)
		}
	}
	otherHeld := make(chan string)
	os.Remove(`C:\steer\held2`)
	go func() { otherHeld <- run("other", "hold 1.1.1.1:80 C:\\steer\\held2") }()
	time.Sleep(time.Second)
	stop := start()
	defer Guard(nil)
	t.Log("a connection from before the rule:", <-held)
	t.Log("one of another program from then:", <-otherHeld)
	check("rules on", "a", all, "vpnA vpnA vpnA vpnA")
	check("rules on", "b", all, "vpnB vpnB vpnB vpnB")
	check("rules on", "other", all, "direct direct any any")
	var wait sync.WaitGroup
	for _, who := range []string{"a", "b"} {
		for _, n := range []string{"tcp 1.1.1.1:80", "udp 1.1.1.1:53"} {
			wait.Go(func() { t.Log("200 in a row,", who, n, run(who, "many "+n)) })
		}
	}
	wait.Wait()
	for range 20 {
		run("a", "shoot 1.1.1.1:53")
	}
	t.Log("names:", run("a", "name example.com"), run("other", "name example.org"))
	mu.Lock()
	t.Log("owner not found:", unknown)
	t.Log("who asks for names:", names)
	mu.Unlock()
	speed("through the adapter")
	for _, pipe := range []bool{false, true} {
		if pipe {
			stop()
			piped = true
			stop = start()
		}
		for _, do := range []string{"flood 198.51.100.7:80", "flood 198.51.100.7:80"} {
			t.Logf("most that the adapter carries, by pipe %v: %s", pipe, run("other", do))
		}
		check("again", "a", all, "vpnA vpnA vpnA vpnA")
	}
	t.Log("the same without the adapter:", run("other", "flood "+flood.Addr().String()))
	t.Log(ps(t, "ping -n 2 1.1.1.1 | Out-String"))

	down("vpnA")
	check("VPN A is off", "a", all, "error error error error")
	check("VPN A is off", "b", tcp4+";"+udp4, "vpnB vpnB")
	check("VPN A is off", "other", tcp4+";"+udp4, "direct direct")

	stop()
	check("our program is gone", "a", all, "error error error error")
	check("our program is gone", "other", tcp4+";"+udp4, "direct direct")

	// The same, with VPNs as their providers hand them out.
	down("vpnB")
	up(t, far(t, "vpnA", "10.66.0", "", whole), false)
	check("A takes the whole internet, no rules", "other", all, "any any any any")
	up(t, far(t, "vpnB", "10.67.0", "", whole), false)
	check("A and B take the whole internet, no rules", "other", tcp4+";"+udp4, "any any")
	for _, n := range []string{"vpnA", "vpnB"} {
		c, err := through(n).Dial(context.Background(), netip.MustParseAddrPort("1.1.1.1:80"))
		if err == nil {
			t.Log("bound to", n, ask(c, "tcp"))
			c.Close()
		} else {
			t.Log("bound to", n, err)
		}
	}
	down("vpnB")
	stop = start()
	check("A takes the whole internet", "a", all, "any any any any")
	check("A takes the whole internet", "other", tcp4+";"+udp4, "any any")
	up(t, far(t, "vpnB", "10.67.0", "", whole), false)
	check("A and B take the whole internet", "a", tcp4+";"+udp4, "any any")
	check("A and B take the whole internet", "b", tcp4+";"+udp4, "any any")
	check("A and B take the whole internet", "other", tcp4+";"+udp4, "any any")
	down("vpnA")
	down("vpnB")
	const halves = "0.0.0.0/1, 128.0.0.0/1, ::/1, 8000::/1"
	up(t, far(t, "vpnA", "10.66.0", "", halves), false)
	up(t, far(t, "vpnB", "10.67.0", "", halves), false)
	check("A and B take both halves", "a", all, "vpnA vpnA vpnA vpnA")
	check("A and B take both halves", "b", all, "vpnB vpnB vpnB vpnB")
	check("A and B take both halves", "other", tcp4+";"+udp4, "direct direct")
	stop()
	down("vpnA")
	down("vpnB")
	if err := Guard(nil); err != nil {
		t.Error(err)
	}
	check("all is removed", "a", tcp4+";"+udp4, "direct direct")
}
