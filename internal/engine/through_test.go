package engine

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/vpn"
)

// otherVPN makes an adapter that leads to a computer which says who it is. All
// of them have the same addresses, as home networks do.
func otherVPN(t *testing.T, dev, says string) {
	t.Helper()
	ns := "nmtest-" + dev
	ip := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
			t.Skipf("ip %v: %v %s", args, err, out)
		}
	}
	ip("netns", "add", ns)
	t.Cleanup(func() { exec.Command("ip", "netns", "del", ns).Run() })
	ip("link", "add", dev, "type", "veth", "peer", "name", "far", "netns", ns)
	t.Cleanup(func() { exec.Command("ip", "link", "del", dev).Run() })
	ip("addr", "add", "10.77.0.2/24", "dev", dev)
	ip("link", "set", dev, "up")
	ip("-n", ns, "addr", "add", "10.77.0.1/24", "dev", "far")
	ip("-n", ns, "link", "set", "far", "up")
	const serve = `import http.server,socket,sys
socket.getfqdn = lambda *a: "" # there is no name server to wait for
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(s):
        s.send_response(200); s.end_headers(); s.wfile.write(sys.argv[1].encode())
    def log_message(s,*a): pass
http.server.ThreadingHTTPServer(("10.77.0.1",80),H).serve_forever()`
	c := exec.Command("ip", "netns", "exec", ns, "python3", "-c", serve, says)
	if err := c.Start(); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
}

func TestThrough(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root for adapters")
	}
	otherVPN(t, "nmta", "from A")
	otherVPN(t, "nmtb", "from B")
	var list atomic.Pointer[[]vpn.VPN]
	list.Store(new([]vpn.VPN))
	old := findVPNs
	findVPNs = func() []vpn.VPN { return *list.Load() }
	t.Cleanup(func() { findVPNs = old; config.SetAdapters(nil) })

	m, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	port := freePort(t)
	update(t, m, func(c *config.Config) {
		c.Settings.ProxyPort = freePort(t)
		c.Forwards = []config.Forward{{ID: "f", Name: "f", Profile: "nm:b", Proto: "tcp", ListenPort: port, TargetHost: "10.77.0.1", TargetPort: 80, Enabled: true}}
		c.Sites = []config.Site{{ID: "s", URL: "http://10.77.0.1/", Profile: "nm:a", Backup: "nm:b", Enabled: true}}
		c.Devices = []config.Device{{ID: "d", Net: "nm:a", Host: "10.77.0.1"}}
	})
	time.Sleep(100 * time.Millisecond) // the first look at the VPNs
	get := func(dial func() (net.Conn, error)) func() (string, error) {
		return func() (string, error) {
			c, err := dial()
			if err != nil {
				return "", err
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(5 * time.Second))
			fmt.Fprint(c, "GET / HTTP/1.0\r\n\r\n")
			b := make([]byte, 4096)
			var all strings.Builder
			for {
				n, err := c.Read(b)
				all.Write(b[:n])
				if err != nil {
					_, body, _ := strings.Cut(all.String(), "\r\n\r\n")
					return body, nil
				}
			}
		}
	}
	site := get(func() (net.Conn, error) { return m.Dial(t.Context(), "tcp", "10.77.0.1:80") })
	forward := get(func() (net.Conn, error) { return net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port)) })
	if out, err := site(); err == nil {
		t.Errorf("a site opened while its VPNs are off: %q", out)
	}
	if s := m.State().Forwards[0].State; s != "waiting" {
		t.Errorf("a port of a VPN that is off is %s", s)
	}
	if _, err := m.OpenSession("nm:a", "10.77.0.1", 80); err == nil {
		t.Error("connected through a VPN that is off")
	}
	set := func(a, b string) {
		var l []vpn.VPN
		for id, dev := range map[string]string{"nm:a": a, "nm:b": b} {
			v := vpn.VPN{ID: id, Name: "VPN " + id[3:], Kind: "OpenVPN", On: dev != ""}
			if dev != "" {
				v.Devs = []string{dev}
			}
			l = append(l, v)
		}
		list.Store(&l)
		m.noteVPNs(l)
	}
	set("nmta", "nmtb")
	expect(t, "site through A", "from A", site)
	expect(t, "port through B", "from B", forward)
	addr, err := m.OpenSession("nm:a", "10.77.0.1", 80)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "connect through A", "from A", get(func() (net.Conn, error) { return net.Dial("tcp", addr) }))
	for _, r := range []Report{m.CheckDevice(t.Context(), "nm:a", "10.77.0.1", 80), m.CheckDevice(t.Context(), "nm:b", "", 0)} {
		for _, s := range r.Steps {
			if s.State != "ok" {
				t.Errorf("check: %+v", r.Steps)
			}
		}
	}
	if r, err := m.Check(t.Context(), "site", "s"); err != nil || len(r.Steps) < 4 || r.Steps[len(r.Steps)-1].Code != "answers" {
		t.Errorf("check of a site: %+v %v", r, err)
	}
	if n := m.State().VPNNames["nm:a"]; n != "VPN a" {
		t.Errorf("name %q", n)
	}

	// The VPNs start in the other order, so that they swap their adapters.
	set("nmtb", "nmta")
	expect(t, "site after the swap", "from B", site)
	expect(t, "port after the swap", "from A", forward)

	set("", "nmta") // the spare one is left
	expect(t, "site through its spare VPN", "from A", site)

	if err := m.ForgetNetwork("nm:b"); err != nil {
		t.Fatal(err)
	}
	if c := m.Config(); len(c.Forwards) != 0 || len(c.Sites) != 1 || c.Sites[0].Backup != "" || len(c.Devices) != 1 {
		t.Errorf("left after a VPN is gone: %+v", c)
	}
	if _, err := site(); err == nil {
		t.Error("the site left another way")
	}
}

func TestPing(t *testing.T) {
	for text, want := range map[string]float64{
		"64 bytes from 10.0.0.1: icmp_seq=1 ttl=64 time=0.045 ms\n": 0.045,
		"64 bytes from 10.0.0.1: icmp_seq=1 ttl=64 time=12.3 ms\n":  12.3,
		"Reply from 10.0.0.1: bytes=32 time<1ms TTL=128\r\n":        1,
		"Reply from 10.0.0.1: bytes=32 time=14ms TTL=57\r\n":        14,
		"Відповідь від 10.0.0.1: байтів=32 час=14мс TTL=57\r\n":     14,
		"Request timed out.\r\n":                                    -1,
		"From 10.0.0.2 icmp_seq=1 Destination Host Unreachable\n":   -1,
	} {
		ms, ok := parsePing(text)
		if !ok {
			ms = -1
		}
		if ms != want {
			t.Errorf("%q: got %v", text, ms)
		}
	}
}

func TestUsesVPNs(t *testing.T) {
	c := config.Default()
	if usesVPNs(c) {
		t.Error("nothing is set up")
	}
	c.Modes = []config.Mode{{VPNs: []string{"nm:x"}}}
	if !usesVPNs(c) {
		t.Error("a mode names a VPN")
	}
}
