package engine

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"testing"
	"time"

	xproxy "golang.org/x/net/proxy"
	"tailscale.com/ipn"
	"tailscale.com/net/netns"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/key"
	"tailscale.com/types/logger"

	"network-mesh/internal/config"
)

// tailnet is a private Tailscale network with its own control server.
type tailnet struct {
	url     string
	control *testcontrol.Server
}

func newTailnet(t *testing.T, derp *tailcfg.DERPMap, domain string) *tailnet {
	c := &testcontrol.Server{
		DERPMap: derp, MagicDNSDomain: domain, Logf: logger.Discard, AllOnline: true,
		DNSConfig: &tailcfg.DNSConfig{Proxied: true},
	}
	c.HTTPTestServer = httptest.NewServer(c)
	t.Cleanup(c.HTTPTestServer.Close)
	return &tailnet{c.HTTPTestServer.URL, c}
}

// device joins an ordinary device to the network.
func (n *tailnet) device(t *testing.T, name string) *tsnet.Server {
	s := &tsnet.Server{Dir: t.TempDir(), Hostname: name, ControlURL: n.url, UserLogf: logger.Discard}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	if _, err := s.Up(ctx); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func (n *tailnet) nodeKey(t *testing.T, name string) key.NodePublic {
	for _, node := range n.control.AllNodes() {
		if node.Hostinfo.Hostname() == name {
			return node.Key
		}
	}
	t.Fatalf("no node %q", name)
	return key.NodePublic{}
}

func ip4(s *tsnet.Server) string { ip, _ := s.TailscaleIPs(); return ip.String() }

// greet answers each line with "<who> <line>".
func greet(c net.Conn, who string) {
	defer c.Close()
	sc := bufio.NewScanner(c)
	for sc.Scan() {
		fmt.Fprintf(c, "%s %s\n", who, sc.Text())
	}
}

func serveGreeter(t *testing.T, s *tsnet.Server, port int, who string) {
	ln, err := s.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go greet(c, who)
		}
	}()
}

func ask(c net.Conn, err error) (string, error) {
	if err != nil {
		return "", err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprintln(c, "hi")
	line, err := bufio.NewReader(c).ReadString('\n')
	return strings.TrimSpace(line), err
}

func eventually(t *testing.T, what string, f func() error) {
	t.Helper()
	var err error
	for deadline := time.Now().Add(40 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if err = f(); err == nil {
			return
		}
	}
	t.Fatalf("%s: %v", what, err)
}

func expect(t *testing.T, what, want string, f func() (string, error)) {
	t.Helper()
	eventually(t, what, func() error {
		got, err := f()
		if err == nil && got != want {
			err = fmt.Errorf("got %q, want %q", got, want)
		}
		return err
	})
}

func freePort(t *testing.T) uint16 {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	// Another program may have the UDP port with the same number.
	pc, err := net.ListenPacket("udp", ln.Addr().String())
	if err != nil {
		return freePort(t)
	}
	pc.Close()
	return uint16(ln.Addr().(*net.TCPAddr).Port)
}

type lab struct {
	work, home                 *tailnet
	workPC, workServer, homePC *tsnet.Server
	homeRouter                 *tsnet.Server
}

const homeLAN = "10.77.0.0/24"

// labZone holds the names of the test networks.
var labZone = officialZone

func newLab(t *testing.T) *lab {
	netns.SetEnabled(false)
	derp := integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1")
	l := &lab{work: newTailnet(t, derp, "work-net."+labZone), home: newTailnet(t, derp, "home-net."+labZone)}
	l.workPC = l.work.device(t, "laptop")
	l.workServer = l.work.device(t, "server")
	l.homePC = l.home.device(t, "nas")
	l.homeRouter = l.home.device(t, "router")
	serveGreeter(t, l.workServer, 80, "work-server")
	serveGreeter(t, l.homePC, 80, "home-nas")
	serveGreeter(t, l.homePC, 81, "home-nas-81")

	// The router answers for the whole home LAN.
	lan := netip.MustParsePrefix(homeLAN)
	l.homeRouter.RegisterFallbackTCPHandler(func(_, dst netip.AddrPort) (func(net.Conn), bool) {
		return func(c net.Conn) { greet(c, "lan-"+dst.String()) }, lan.Contains(dst.Addr())
	})
	lc, err := l.homeRouter.LocalClient()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lc.EditPrefs(t.Context(), &ipn.MaskedPrefs{
		Prefs: ipn.Prefs{AdvertiseRoutes: []netip.Prefix{lan}}, AdvertiseRoutesSet: true,
	}); err != nil {
		t.Fatal(err)
	}
	l.home.control.SetSubnetRoutes(l.home.nodeKey(t, "router"), []netip.Prefix{lan})

	// UDP echo on the home NAS.
	pc, err := l.homePC.ListenPacket("udp", ip4(l.homePC)+":53")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		b := make([]byte, 1500)
		for {
			n, a, err := pc.ReadFrom(b)
			if err != nil {
				return
			}
			pc.WriteTo(append([]byte("udp "), b[:n]...), a)
		}
	}()
	return l
}

func newManager(t *testing.T, l *lab, dir string) *Manager {
	m, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	update(t, m, func(c *config.Config) {
		c.Settings.ProxyPort = freePort(t)
		c.Profiles = []config.Profile{
			{ID: "w", Name: "Work", Alias: "work", Hostname: "many-w", ControlURL: l.work.url, AcceptRoutes: true, Enabled: true},
			{ID: "h", Name: "Home", Alias: "home", Hostname: "many-h", ControlURL: l.home.url, AcceptRoutes: true, Enabled: true},
		}
	})
	return m
}

func update(t *testing.T, m *Manager, f func(c *config.Config)) {
	t.Helper()
	if err := m.Update(func(c *config.Config) error { f(c); return nil }); err != nil {
		t.Fatal(err)
	}
}

func waitOn(t *testing.T, m *Manager, peers int, ids ...string) {
	t.Helper()
	eventually(t, "networks connect", func() error {
		for _, p := range m.State().Profiles {
			for _, id := range ids {
				if p.ID == id && (p.State != "on" || len(p.Peers) < peers) {
					return fmt.Errorf("%s is %s with %d peers", id, p.State, len(p.Peers))
				}
			}
		}
		return nil
	})
}

func TestTwoNetworks(t *testing.T) {
	l := newLab(t)
	dir := t.TempDir()
	m := newManager(t, l, dir)
	waitOn(t, m, 2, "w", "h")

	proxyAddr := fmt.Sprintf("127.0.0.1:%d", m.Config().Settings.ProxyPort)
	socks, err := xproxy.SOCKS5("tcp", proxyAddr, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("proxy reaches both networks at once", func(t *testing.T) {
		for addr, want := range map[string]string{
			"server.work-net.ts.net:80": "work-server",
			"nas.home-net.ts.net:80":    "home-nas",
			"server:80":                 "work-server",
			"nas:80":                    "home-nas",
			"server.work.tsm:80":        "work-server",
			"nas.home.tsm:80":           "home-nas",
			"10.77.0.9:22":              "lan-10.77.0.9:22",
			// The test servers hand out the same addresses in both networks,
			// so only an alias tells them apart.
			ip4(l.workServer) + ".work.tsm:80": "work-server",
			ip4(l.homePC) + ".home.tsm:80":     "home-nas",
		} {
			expect(t, addr, want+" hi", func() (string, error) { return ask(socks.Dial("tcp", addr)) })
		}
	})

	t.Run("proxy refuses what is not in a known network", func(t *testing.T) {
		for _, addr := range []string{"ghost.work-net.ts.net:80", "nas.nosuch.tsm:80", "x.tsm:80"} {
			if _, err := m.Dial(t.Context(), "tcp", addr); !errors.Is(err, ErrNotInNetwork) {
				t.Errorf("%s: got %v", addr, err)
			}
		}
		// A network must never carry an address that it does not own.
		if _, err := m.conn("w").dial(t.Context(), "tcp", "127.0.0.1", 80); !errors.Is(err, ErrNotInNetwork) {
			t.Errorf("dial outside the network: %v", err)
		}
	})

	t.Run("http proxy and direct", func(t *testing.T) {
		site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "outside") }))
		defer site.Close()
		ln, err := l.homePC.Listen("tcp", ":8080")
		if err != nil {
			t.Fatal(err)
		}
		go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "nas site") }))
		get := func(u string) (string, error) {
			pu, _ := url.Parse("http://" + proxyAddr)
			tr := &http.Transport{DialContext: (&net.Dialer{}).DialContext, Proxy: http.ProxyURL(pu)}
			// ProxyURL is used for loopback targets too, unlike the environment.
			r, err := (&http.Client{Transport: tr, Timeout: 10 * time.Second}).Get(u)
			if err != nil {
				return "", err
			}
			defer r.Body.Close()
			b, err := io.ReadAll(r.Body)
			return string(b), err
		}
		expect(t, "nas site", "nas site", func() (string, error) { return get("http://nas:8080/") })
		expect(t, "outside", "outside", func() (string, error) { return get(site.URL) })
		update(t, m, func(c *config.Config) { c.Settings.AllowDirect = false })
		if got, _ := get(site.URL); got == "outside" {
			t.Error("direct connections are off, but the proxy still opened one")
		}
		update(t, m, func(c *config.Config) { c.Settings.AllowDirect = true })
	})

	t.Run("pac", func(t *testing.T) {
		req, _ := http.NewRequest("GET", "http://"+proxyAddr+"/proxy.pac", nil)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		for _, s := range []string{".work-net.ts.net", ".home-net.ts.net", "10.77.0.0", "255.255.255.0"} {
			if !strings.Contains(string(b), s) {
				t.Errorf("no %s in %s", s, b)
			}
		}
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		r, err = http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusForbidden {
			t.Errorf("a web page got the PAC file: %s", r.Status)
		}
	})

	t.Run("local ports", func(t *testing.T) {
		tcp, udp := freePort(t), freePort(t)
		update(t, m, func(c *config.Config) {
			c.Forwards = []config.Forward{
				{ID: "1", Profile: "h", Proto: "tcp", ListenPort: tcp, TargetHost: "nas", TargetPort: 81, Enabled: true},
				{ID: "2", Profile: "h", Proto: "udp", ListenPort: udp, TargetHost: "nas", TargetPort: 53, Enabled: true},
			}
		})
		expect(t, "tcp", "home-nas-81 hi", func() (string, error) {
			return ask(net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", tcp)))
		})
		expect(t, "udp", "udp hi", func() (string, error) { return ask(net.Dial("udp", fmt.Sprintf("127.0.0.1:%d", udp))) })
	})

	bridgeIP := func() string { return m.State().Profiles[0].IPs[0] }
	dialWork := func(network, addr string) func() (string, error) {
		return func() (string, error) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			return ask(l.workPC.Dial(ctx, network, addr))
		}
	}

	t.Run("no bridge, no access", func(t *testing.T) {
		if got, err := dialWork("tcp", bridgeIP()+":81")(); err == nil {
			t.Fatalf("a work device reached %q without a bridge", got)
		}
	})

	t.Run("bridges", func(t *testing.T) {
		update(t, m, func(c *config.Config) {
			c.Bridges = []config.Bridge{
				{ID: "p", Kind: "port", From: "w", To: "h", Proto: "tcp", ListenPort: 8000, TargetHost: "nas", TargetPort: 80, Enabled: true},
				{ID: "u", Kind: "port", From: "w", To: "h", Proto: "udp", ListenPort: 53, TargetHost: "nas", TargetPort: 53, Enabled: true},
				{ID: "d", Kind: "device", From: "w", To: "h", TargetHost: "nas", Enabled: true},
				{ID: "s", Kind: "subnet", From: "w", To: "h", Subnets: []string{homeLAN}, Enabled: true},
			}
		})
		expect(t, "tcp port", "home-nas hi", dialWork("tcp", bridgeIP()+":8000"))
		expect(t, "udp port", "udp hi", dialWork("udp", bridgeIP()+":53"))
		expect(t, "whole device", "home-nas-81 hi", dialWork("tcp", bridgeIP()+":81"))

		subnet := func() string { return m.State().Bridges[3].State }
		expect(t, "asks for approval", "approval", func() (string, error) { return subnet(), nil })
		l.work.control.SetSubnetRoutes(l.work.nodeKey(t, "many-w"), []netip.Prefix{netip.MustParsePrefix(homeLAN)})
		expect(t, "approved", "on", func() (string, error) { return subnet(), nil })
		lc, _ := l.workPC.LocalClient()
		if _, err := lc.EditPrefs(t.Context(), &ipn.MaskedPrefs{Prefs: ipn.Prefs{RouteAll: true}, RouteAllSet: true}); err != nil {
			t.Fatal(err)
		}
		expect(t, "subnet", "lan-10.77.0.5:443 hi", dialWork("tcp", "10.77.0.5:443"))

		if b := m.State().Bridges[0]; b.Total == 0 || b.Bytes == 0 {
			t.Errorf("no traffic counted: %+v", b.LinkState)
		}

		update(t, m, func(c *config.Config) { c.Bridges[0].Enabled = false; c.Bridges[2].Enabled = false })
		eventually(t, "a disabled bridge closes", func() error {
			if got, err := dialWork("tcp", bridgeIP()+":8000")(); err == nil {
				return fmt.Errorf("still answers %q", got)
			}
			return nil
		})
	})

	t.Run("offline network is refused, others keep working", func(t *testing.T) {
		update(t, m, func(c *config.Config) { c.Profile("h").Enabled = false })
		eventually(t, "home stops", func() error {
			if s := m.State().Profiles[1].State; s != "off" {
				return errors.New(s)
			}
			return nil
		})
		if _, err := m.Dial(t.Context(), "tcp", "nas.home-net.ts.net:80"); !errors.Is(err, ErrOffline) {
			t.Errorf("got %v, want offline", err)
		}
		if s := m.State().Bridges[1].State; s != "waiting" {
			t.Errorf("bridge is %s", s)
		}
		expect(t, "work", "work-server hi", func() (string, error) { return ask(socks.Dial("tcp", "server:80")) })

		update(t, m, func(c *config.Config) { c.Profile("h").Enabled = true })
		waitOn(t, m, 2, "h")
		expect(t, "udp bridge recovers", "udp hi", dialWork("udp", bridgeIP()+":53"))
	})

	t.Run("restart keeps identity", func(t *testing.T) {
		before := m.State().Profiles[0].IPs[0]
		nodes := l.work.control.NumNodes()
		m.Close()
		m2, err := New(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer m2.Close()
		waitOn(t, m2, 2, "w", "h")
		if after := m2.State().Profiles[0].IPs[0]; after != before || l.work.control.NumNodes() != nodes {
			t.Errorf("address changed from %s to %s", before, after)
		}
		if err := m2.RemoveProfile(t.Context(), "h"); err != nil {
			t.Fatal(err)
		}
		eventually(t, "identity is deleted", func() error {
			if _, err := os.Stat(profileDir(dir, "h")); err == nil {
				return errors.New("still there")
			}
			return nil
		})
		if c := m2.Config(); len(c.Bridges) != 0 || len(c.Forwards) != 0 || len(c.Profiles) != 1 {
			t.Errorf("leftovers: %+v", c)
		}
	})
}

func TestLogin(t *testing.T) {
	netns.SetEnabled(false)
	n := newTailnet(t, integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1"), "auth-net.ts.net")
	n.control.RequireAuth = true
	m, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	update(t, m, func(c *config.Config) {
		c.Settings.ProxyPort = freePort(t)
		c.Profiles = []config.Profile{{ID: "a", Name: "A", Alias: "a", Hostname: "a", ControlURL: n.url, Enabled: true}}
	})
	var authURL string
	eventually(t, "login page", func() error {
		p := m.State().Profiles[0]
		authURL = p.AuthURL
		if p.State != "login" {
			return errors.New(p.State)
		}
		return nil
	})
	if !n.control.CompleteAuth(authURL) {
		t.Fatalf("server does not know %s", authURL)
	}
	waitOn(t, m, 0, "a")
	if err := m.Logout(t.Context(), "a"); err != nil {
		t.Fatal(err)
	}
	if p := m.Config().Profiles[0]; p.Enabled {
		t.Error("still enabled after logout")
	}
}

var labFlag = flag.Bool("lab", false, "run two test networks until interrupted, for trying the app by hand")

func TestLab(t *testing.T) {
	if !*labFlag {
		t.Skip("use -lab")
	}
	l := newLab(t)
	for _, d := range []*tsnet.Server{l.homePC, l.workServer} {
		ln, err := d.Listen("tcp", ":8080")
		if err != nil {
			t.Fatal(err)
		}
		go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, "<title>%s</title><h1>Hello from %s</h1>%s", d.Hostname, d.Hostname, r.Host)
		}))
	}
	fmt.Printf("work %s\nhome %s\nREADY\n", l.work.url, l.home.url)
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt)
	<-ch
}

func TestSites(t *testing.T) {
	l := newLab(t)
	m := newManager(t, l, t.TempDir())
	waitOn(t, m, 2, "w", "h")
	lan, all4, all6 := netip.MustParsePrefix(homeLAN), netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("::/0")
	// The router is an exit node too, and says where a connection wanted to go.
	l.homeRouter.RegisterFallbackTCPHandler(func(_, dst netip.AddrPort) (func(net.Conn), bool) {
		return func(c net.Conn) { greet(c, "exit-"+dst.String()) }, true
	})
	lc, _ := l.homeRouter.LocalClient()
	if _, err := lc.EditPrefs(t.Context(), &ipn.MaskedPrefs{
		Prefs: ipn.Prefs{AdvertiseRoutes: []netip.Prefix{lan, all4, all6}}, AdvertiseRoutesSet: true,
	}); err != nil {
		t.Fatal(err)
	}
	l.home.control.SetSubnetRoutes(l.home.nodeKey(t, "router"), []netip.Prefix{lan, all4, all6})

	site := func(id, addr, profile string) config.Site {
		return config.Site{ID: id, URL: addr, Profile: profile, Enabled: true}
	}
	before := m.State().PAC
	if before != m.State().PAC {
		t.Error("the PAC version is not stable")
	}
	update(t, m, func(c *config.Config) {
		c.Sites = []config.Site{
			site("net", "https://10.77.0.4/x", "h"),
			site("dev", "nas", "h"),
			site("pub", "http://203.0.113.5", "h"),
			site("wrong", "http://203.0.113.6", "w"),
		}
	})
	if m.State().PAC == before || !strings.Contains(m.pac(1), "203.0.113.5") {
		t.Error("the PAC file does not know the sites")
	}
	open := func(addr string) func() (string, error) {
		return func() (string, error) { return ask(m.Dial(t.Context(), "tcp", addr)) }
	}
	expect(t, "device", "home-nas hi", open("nas:80"))
	expect(t, "subnet", "exit-10.77.0.4:443 hi", open("10.77.0.4:443"))
	// code is the first thing that is wrong with a site.
	code := func(id string) string {
		r, err := m.Check(t.Context(), "site", id)
		if err != nil {
			return err.Error()
		}
		for _, st := range r.Steps {
			if st.State == "fail" && st.Key != "web" { // the test exit node speaks no HTTP
				return st.Key + " " + st.Code
			}
		}
		return ""
	}
	for _, id := range []string{"pub", "wrong"} {
		if got := code(id); got != "find missing" {
			t.Errorf("%s without an exit node: %s", id, got)
		}
	}
	var exit string
	eventually(t, "exit node is offered", func() error {
		for _, p := range m.State().Profiles[1].Peers {
			if p.Exit {
				exit = p.ID
				return nil
			}
		}
		return errors.New("no exit node")
	})
	update(t, m, func(c *config.Config) { c.Profile("h").ExitNode = exit })
	expect(t, "public site", "exit-203.0.113.5:80 hi", open("203.0.113.5:80"))
	expect(t, "check", "", func() (string, error) { return code("pub"), nil })
	// The exit node is for assigned sites only.
	if _, err := m.conn("h").dial(t.Context(), "tcp", "203.0.113.7", 80); !errors.Is(err, ErrNotInNetwork) {
		t.Errorf("a bridge could use the exit node: %v", err)
	}
	if c, _, err := m.route("203.0.113.7"); c != nil || err != nil {
		t.Errorf("another address goes through a network: %v", err)
	}
	if got := code("wrong"); got != "find missing" {
		t.Errorf("a site leaked out of its network: %s", got)
	}
	update(t, m, func(c *config.Config) { c.Profile("h").ExitNode = "nosuch" })
	expect(t, "missing exit node", "port exit", func() (string, error) { return code("pub"), nil })
	update(t, m, func(c *config.Config) { c.Profile("h").Enabled = false })
	expect(t, "network off", "net off", func() (string, error) { return code("pub"), nil })
	if _, err := open("203.0.113.5:80")(); !errors.Is(err, ErrOffline) {
		t.Errorf("network off: %v", err)
	}
}

// TestBridgePorts goes through every port of a bridge with several, and through
// none of those that were taken out of it.
func TestBridgePorts(t *testing.T) {
	l := newLab(t)
	m := newManager(t, l, t.TempDir())
	waitOn(t, m, 2, "w", "h")
	self := m.State().Profiles[0].IPs[0]
	first, second, other := localGreeter(t, "127.0.0.1:0", "first"), localGreeter(t, "127.0.0.1:0", "second"), localGreeter(t, "127.0.0.1:0", "other")
	from := func(s *tsnet.Server, port uint16) func() (string, error) {
		return func() (string, error) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			return ask(s.Dial(ctx, "tcp", fmt.Sprintf("%s:%d", self, port)))
		}
	}
	bridge := func(more, allow string) {
		update(t, m, func(c *config.Config) {
			c.Bridges = []config.Bridge{{ID: "p", Kind: "port", From: "w", To: config.SystemAny, Proto: "tcp", ListenPort: 8000, TargetHost: "127.0.0.1", TargetPort: first, More: more, Enabled: true, Allow: []string{allow}}}
		})
	}
	bridge(fmt.Sprint(second), ip4(l.workPC))
	expect(t, "first port", "first hi", from(l.workPC, 8000))
	expect(t, "second port", "second hi", from(l.workPC, second))
	if got, err := from(l.workPC, other)(); err == nil {
		t.Errorf("a port outside the bridge answers %q", got)
	}
	if got, err := from(l.workServer, second)(); err == nil {
		t.Errorf("a device that is not allowed got %q from the second port", got)
	}
	bridge(fmt.Sprint(other), ip4(l.workPC))
	expect(t, "the port after a change", "other hi", from(l.workPC, other))
	if got, err := from(l.workPC, second)(); err == nil {
		t.Errorf("a port taken out of the bridge answers %q", got)
	}

	// The same with UDP, and from a network of the computer.
	echo := func(who string) uint16 {
		c, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		go func() {
			b := make([]byte, 100)
			for {
				_, from, err := c.ReadFrom(b)
				if err != nil {
					return
				}
				c.WriteTo([]byte(who+" hi\n"), from)
			}
		}()
		return uint16(c.LocalAddr().(*net.UDPAddr).Port)
	}
	u1, u2 := echo("first"), echo("second")
	udp := func(s *tsnet.Server, port uint16) func() (string, error) {
		return func() (string, error) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			c, err := s.Dial(ctx, "udp", fmt.Sprintf("%s:%d", self, port))
			if err == nil {
				c.SetDeadline(time.Now().Add(2 * time.Second))
			}
			return ask(c, err)
		}
	}
	in, nas := freePort(t), uint16(80)
	update(t, m, func(c *config.Config) {
		c.Bridges = []config.Bridge{
			{ID: "u", Kind: "port", From: "w", To: config.SystemAny, Proto: "udp", ListenPort: 8000, TargetHost: "127.0.0.1", TargetPort: u1, More: fmt.Sprint(u2), Enabled: true, Allow: []string{ip4(l.workPC)}},
			{ID: "s", Kind: "port", From: config.SystemAny, To: "h", Proto: "tcp", ListenPort: in, TargetHost: "nas", TargetPort: nas, More: "8081", Enabled: true, Allow: []string{"127.0.0.1"}},
			{ID: "no", Kind: "port", From: config.SystemAny, To: "h", Proto: "tcp", ListenPort: freePort(t), TargetHost: "nas", TargetPort: nas, More: "8082", Enabled: true, Allow: []string{"192.0.2.1"}},
		}
	})
	expect(t, "first UDP port", "first hi", udp(l.workPC, 8000))
	expect(t, "second UDP port", "second hi", udp(l.workPC, u2))
	if got, err := udp(l.workServer, u2)(); err == nil {
		t.Errorf("a device that is not allowed got %q by UDP", got)
	}
	expect(t, "from the computer", "home-nas hi", func() (string, error) { return ask(net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", in))) })
	eventually(t, "the second port of the computer", func() error {
		c, err := net.Dial("tcp", "127.0.0.1:8081")
		if err == nil {
			c.Close()
		}
		return err
	})
	if got, err := ask(net.Dial("tcp", "127.0.0.1:8082")); err == nil {
		t.Errorf("an address that is not allowed got %q from the second port", got)
	}
}

func TestBridgeLimits(t *testing.T) {
	l := newLab(t)
	m := newManager(t, l, t.TempDir())
	waitOn(t, m, 2, "w", "h")
	ids := map[string]string{}
	for _, p := range m.State().Profiles[0].Peers {
		ids[p.Name] = p.ID
	}
	self := m.State().Profiles[0].IPs[0]
	from := func(s *tsnet.Server, network, port string) func() (string, error) {
		return func() (string, error) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			c, err := s.Dial(ctx, network, self+":"+port)
			if err == nil {
				c.SetDeadline(time.Now().Add(2 * time.Second))
			}
			return ask(c, err)
		}
	}
	update(t, m, func(c *config.Config) {
		c.Bridges = []config.Bridge{
			{ID: "p", Kind: "port", From: "w", To: "h", Proto: "tcp", ListenPort: 8000, TargetHost: "nas", TargetPort: 80, Enabled: true, Allow: []string{config.AllowNode + ids["laptop"]}},
			{ID: "u", Kind: "port", From: "w", To: "h", Proto: "udp", ListenPort: 53, TargetHost: "nas", TargetPort: 53, Enabled: true, Allow: []string{ip4(l.workServer)}},
		}
	})
	expect(t, "allowed device", "home-nas hi", from(l.workPC, "tcp", "8000"))
	expect(t, "allowed address", "udp hi", from(l.workServer, "udp", "53"))
	if got, err := from(l.workServer, "tcp", "8000")(); err == nil {
		t.Errorf("a device that is not allowed got %q", got)
	}
	if got, err := from(l.workPC, "udp", "53")(); err == nil {
		t.Errorf("an address that is not allowed got %q", got)
	}
	var log []ConnEntry
	eventually(t, "log", func() error {
		if log = m.BridgeLog("p"); len(log) < 2 || log[1].Seconds < 0 {
			return fmt.Errorf("%+v", log)
		}
		return nil
	})
	if !log[0].Denied || log[0].Device != "server" || log[1].Denied || log[1].Device != "laptop" || log[1].Bytes == 0 || !strings.HasSuffix(log[1].To, ":8000") {
		t.Errorf("log: %+v", log)
	}

	at := time.Now().Add(time.Second)
	update(t, m, func(c *config.Config) { c.Bridges[0].Expires = &at })
	eventually(t, "temporary bridge ends", func() error {
		if b := m.Config().Bridges[0]; b.Enabled || b.Expires != nil {
			return errors.New("still on")
		}
		return nil
	})
	if saved, err := config.Load(m.dir); err != nil || saved.Bridges[0].Enabled {
		t.Error("the end of the bridge is not saved")
	}
	if len(m.BridgeLog("p")) < 2 {
		t.Error("the log is gone")
	}
}

func TestCheck(t *testing.T) {
	l := newLab(t)
	m := newManager(t, l, t.TempDir())
	waitOn(t, m, 2, "w", "h")
	steps := func(r Report) string {
		var s []string
		for _, st := range r.Steps {
			if st.Key == "path" {
				st.Code = "any"
			}
			s = append(s, st.Key+"="+st.State+"/"+st.Code)
		}
		return strings.Join(s, " ")
	}
	ln, err := l.homePC.Listen("tcp", ":8080")
	if err != nil {
		t.Fatal(err)
	}
	go http.Serve(ln, http.NotFoundHandler())
	update(t, m, func(c *config.Config) {
		c.Sites = []config.Site{{ID: "s", URL: "http://nas:8080", Profile: "h", Enabled: true}, {ID: "tls", URL: "https://nas.home-net.ts.net:8080", Profile: "h", Enabled: true}}
		c.Forwards = []config.Forward{{ID: "f", Profile: "h", Proto: "udp", ListenPort: freePort(t), TargetHost: "nas", TargetPort: 53, Enabled: true}}
		c.Bridges = []config.Bridge{{ID: "b", Kind: "subnet", From: "w", To: "h", Subnets: []string{homeLAN}, Enabled: true}}
	})
	good := "net=ok/on find=ok/found path=ok/any "
	for _, tt := range []struct {
		host string
		port uint16
		want string
	}{
		{"nas", 80, good + "port=ok/open"},
		{"nas", 9, good + "port=fail/closed"},
		{"nas", 0, strings.TrimSpace(good)},
		{"ghost", 80, "net=ok/on find=fail/missing"},
		{"10.77.0.9", 80, "net=ok/on find=ok/router path=ok/any port=ok/open"},
	} {
		if got := steps(m.CheckDevice(t.Context(), "h", tt.host, tt.port)); got != tt.want {
			t.Errorf("%s:%d: got %s, want %s", tt.host, tt.port, got, tt.want)
		}
	}
	want := map[string]string{
		"w": "net=ok/on", "h": "net=ok/on",
		"s": good + "port=ok/open web=ok/answers", "tls": good + "port=ok/open web=fail/nohttps",
		"f": good + "port=warn/udp",
	}
	expect(t, "bridge asks for approval", "net=ok/on route=fail/approval net=ok/on find=ok/router path=ok/any", func() (string, error) {
		r, err := m.Check(t.Context(), "bridge", "b")
		return steps(r), err
	})
	for _, r := range m.CheckAll(t.Context()) {
		if w, ok := want[r.ID]; ok && steps(r) != w {
			t.Errorf("%s: got %s, want %s", r.ID, steps(r), w)
		}
	}
	addr, err := m.OpenSession("h", "nas", 80)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "session", "home-nas hi", func() (string, error) { return ask(net.Dial("tcp", addr)) })
}
