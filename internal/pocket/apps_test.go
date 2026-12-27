package pocket

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"tailscale.com/net/netns"
)

// Every program has its own way, and none of them slips out when that is away.
func TestApps(t *testing.T) {
	netns.SetEnabled(false)
	uA, fileA, _ := newWireGuard(t, "10.50.0.2", "0.0.0.0/0", "10.50.0.1")
	host(t, uA, "10.50.0.1", "router A", "example.com")
	host(t, uA, "93.184.216.34", "site A", "")
	uB, fileB, devB := newWireGuard(t, "10.50.0.2", "0.0.0.0/0", "10.50.0.1")
	host(t, uB, "10.50.0.1", "router B", "example.com")
	host(t, uB, "93.184.216.34", "site B", "")
	uC, fileC, _ := newWireGuard(t, "10.80.0.2", "10.80.0.0/24", "10.80.0.1")
	host(t, uC, "10.80.0.5", "office", "")

	// A server that is reached only past all networks.
	var self string
	for _, p := range hostPrefixes(t) {
		if p.Addr().Is4() && p.Addr().IsGlobalUnicast() {
			self = p.Addr().String()
		}
	}
	if self == "" {
		t.Skip("this computer has no address")
	}
	ln, err := net.Listen("tcp", self+":0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go serve(ln, "outside")
	outside := ln.Addr().String()

	m := newManager(t, t.TempDir())
	var now atomic.Value // the program that opens the next connection
	now.Store("org.browser")
	var asked atomic.Int64
	m.SetOwner(func(proto string, src, dst netip.AddrPort) ([]string, bool) {
		asked.Add(1)
		if a := now.Load().(string); a != "" {
			return strings.Fields(a), true
		}
		return nil, false
	})
	phone := phoneApps(t, m)
	as := func(app string) *ustack { now.Store(app); return phone }
	a := add(t, m, Net{Name: "A", Kind: KindWireGuard, Conf: fileA})
	b := add(t, m, Net{Name: "B", Kind: KindWireGuard, Conf: fileB})
	c := add(t, m, Net{Name: "C", Kind: KindWireGuard, Conf: fileC})
	call(t, m, "power", map[string]any{"on": true})
	waitOn(t, m, a, b, c)
	expect(t, as("org.browser"), "tcp", "10.80.0.5:80", "office hi")
	if asked.Load() != 0 {
		t.Error("the phone was asked although there are no rules")
	}
	if p, _ := m.WaitPlan(0); len(p.Routes) > 8 {
		t.Error("everything comes here without need:", p.Routes)
	}

	site := "93.184.216.34:80"
	call(t, m, "app", map[string]any{"id": "org.chat", "net": a})
	call(t, m, "app", map[string]any{"id": "org.video", "net": b})
	eventually(t, "everything comes here", func() error {
		p, _ := m.WaitPlan(0)
		for _, ip := range []string{"93.184.216.34", "2001:db8::1", "198.18.0.9"} {
			if !slices.ContainsFunc(p.Routes, func(r string) bool { return netip.MustParsePrefix(r).Contains(netip.MustParseAddr(ip)) }) {
				return fmt.Errorf("%s: %v", ip, p.Routes)
			}
		}
		for _, ip := range []string{"239.255.255.250", "ff02::fb", "255.255.255.255"} {
			if slices.ContainsFunc(p.Routes, func(r string) bool { return netip.MustParsePrefix(r).Contains(netip.MustParseAddr(ip)) }) {
				return fmt.Errorf("%s should stay in the Wi-Fi: %v", ip, p.Routes)
			}
		}
		return nil
	})
	expect(t, as("org.chat"), "tcp", site, "site A hi")
	expect(t, as("org.video"), "tcp", site, "site B hi")
	expect(t, as("com.shared org.video"), "tcp", site, "site B hi")
	expect(t, as("org.video"), "udp", "93.184.216.34:7", "site B hi")
	expect(t, as("org.browser"), "tcp", outside, "outside hi")
	expect(t, as("org.video"), "tcp", "10.80.0.5:80", "office hi")
	refused := func(app, addr string) {
		t.Helper()
		if got, err := say(as(app), "tcp", addr); err == nil {
			t.Errorf("%q reached %s: %s", app, addr, got)
		}
	}
	refused("org.chat", outside)
	refused("", outside) // nobody knows who it is
	expect(t, as(""), "tcp", "10.80.0.5:80", "office hi")
	// Where the phone says who asks for a name, its own network answers.
	as("org.video")
	if ip := waitName(t, phone, "www.example.com"); ip != "10.50.0.1" {
		t.Error(ip)
	}

	// Another network for the program ends the connections over the old one, and
	// only those.
	hold := func(app string) net.Conn {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		c, err := as(app).dial(ctx, "tcp", netip.MustParseAddrPort(site))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	chat, video := hold("org.chat"), hold("org.video")
	call(t, m, "app", map[string]any{"id": "org.chat", "net": b})
	chat.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := chat.Read(make([]byte, 1)); err == nil || errIsTimeout(err) {
		t.Error("the old connection goes on:", err)
	}
	video.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if _, err := video.Read(make([]byte, 1)); !errIsTimeout(err) {
		t.Error("another program lost its connection:", err)
	}
	expect(t, as("org.chat"), "tcp", site, "site B hi")

	// The network goes away: at first unnoticed, then switched off.
	devB.Down()
	refused("org.chat", outside)
	call(t, m, "setNet", map[string]any{"id": b, "on": false})
	eventually(t, "off", func() error {
		if s := m.State().Nets[1].State; s != stOff {
			return errors.New(s)
		}
		return nil
	})
	refused("org.chat", outside)
	refused("org.chat", site)
	if _, code, _ := name(as("org.chat"), "www.example.com", dnsmessage.TypeA); code != dnsmessage.RCodeServerFailure {
		t.Error("the name went another way:", code)
	}
	expect(t, as("org.browser"), "tcp", outside, "outside hi")

	// The rest through A, the program outside the VPN, and as before.
	call(t, m, "internet", map[string]any{"id": a})
	expect(t, as("org.browser"), "tcp", site, "site A hi")
	refused("org.video", site)
	call(t, m, "app", map[string]any{"id": "org.video", "net": "outside"})
	if s := m.State(); !slices.Equal(s.Skip, []string{"org.video"}) || len(s.Apps) != 1 {
		t.Error(s.Skip, s.Apps)
	}
	call(t, m, "app", map[string]any{"id": "org.video", "net": ""})
	call(t, m, "removeNet", map[string]any{"id": b})
	if s := m.State(); len(s.Skip) != 0 || len(s.Apps) != 0 {
		t.Error(s.Skip, s.Apps)
	}
	if _, err := m.call("app", []byte(`{"id":"org.chat","net":"00000000"}`)); err == nil {
		t.Error("a rule for a network that does not exist")
	}
}

// One port of a program stays one port outside, whoever it talks to.
func TestSharedUDP(t *testing.T) {
	u := &sharedUDP{socks: map[netip.AddrPort]*sharedSocket{}}
	src := netip.MustParseAddrPort("198.18.0.1:5000")
	var ports []int
	var conns []net.Conn
	for range 2 {
		far, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer far.Close()
		c, err := u.dial(src, far.LocalAddr().(*net.UDPAddr).AddrPort())
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
		c.Write([]byte("hi"))
		b := make([]byte, 100)
		n, from, err := far.ReadFrom(b)
		if err != nil || string(b[:n]) != "hi" {
			t.Fatal(err)
		}
		ports = append(ports, from.(*net.UDPAddr).Port)
		far.WriteTo([]byte("answer"), from)
		if n, err = c.Read(b); err != nil || string(b[:n]) != "answer" {
			t.Fatal(string(b[:n]), err)
		}
	}
	if ports[0] != ports[1] {
		t.Error(ports)
	}
	for _, c := range conns {
		c.Close()
		if _, err := c.Read(make([]byte, 1)); err != io.EOF {
			t.Error(err)
		}
	}
	if len(u.socks) != 0 {
		t.Error("the port stays open")
	}
}

func TestProcOwner(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	check := func(proto string, c net.Conn, dst netip.AddrPort) {
		t.Helper()
		src := netip.MustParseAddrPort(c.LocalAddr().String())
		if got := ProcOwner(proto, src, dst); got != os.Getuid() {
			t.Error(proto, got)
		}
	}
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	dst := netip.MustParseAddrPort(ln.Addr().String())
	check("tcp", c, dst)
	if got := ProcOwner("tcp", netip.MustParseAddrPort("127.0.0.1:1"), dst); got != -1 {
		t.Error("found a connection that is not there:", got)
	}
	pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	check("udp", pc, dst)
}
