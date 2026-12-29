package engine

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"network-mesh/internal/steer"
)

// TestHomeNames reads the names of sites in what a device sends through the
// computer and its VPN.
func TestHomeNames(t *testing.T) {
	lo := 0
	l, _ := net.Interfaces()
	for _, i := range l {
		if i.Flags&net.FlagLoopback != 0 {
			lo = i.Index
		}
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:443")
	if err != nil && os.Getenv("CI") == "" {
		t.Skip(err)
	} else if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { time.Sleep(200 * time.Millisecond); c.Close() }()
		}
	}()
	lab := newVisitsLab(t)
	tv, other := netip.MustParseAddr("192.0.2.5"), netip.MustParseAddr("192.0.2.6")
	v := &lab.m.visits
	v.saved = savedVisits{From: VisitsHome, Days: 1, Devices: []VisitDevice{{MAC: kid, Name: "Phone"}}}
	v.macs = map[netip.Addr]string{tv: kid, other: tab}
	if err := lab.m.familyPage(); err != nil {
		t.Fatal(err)
	}
	s := homeState{set: true, visits: v, now: homeLink{net: netip.MustParsePrefix("192.0.2.0/24"), vpn: lo}}
	open := func(from netip.Addr, site string) {
		t.Helper()
		web := netip.MustParseAddrPort("127.0.0.1:443")
		w, theirs := s.wayOf("tcp", netip.AddrPortFrom(from, 5000), web)
		if w == nil || !theirs {
			t.Fatalf("%v, %v", w, theirs)
		}
		c, err := w.Dial(context.Background(), web)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		tls.Client(c, &tls.Config{ServerName: site}).Handshake()
	}
	// Windows itself passes them on, and the service sends copies.
	direct := homeState{set: true, visits: v, now: homeLink{net: s.now.net, lan: lo, card: lo, direct: true}}
	hello := []byte{0x45, 0, 0, 28 + 29, 0, 0, 0, 0, 64, 17, 0, 0, 192, 0, 2, 5, 1, 1, 1, 1, 20, 0, 0, 53, 0, 0, 0, 0}
	direct.passed().Packet(append(hello, strings.Replace(dnsQuery, "example", "another", 1)...))
	direct.passed().Device(tv, true)
	if d := direct.seen[tv]; d == nil || d.answered.IsZero() {
		t.Error("the device without a VPN does not count as connected")
	}
	open(tv, "films.example")
	open(other, "other.example")
	if d := s.seen[tv]; d == nil || d.answered.IsZero() {
		t.Error("the device does not count as connected")
	}
	dns := netip.MustParseAddrPort("127.0.0.1:53")
	w, _ := s.wayOf("udp", netip.AddrPortFrom(tv, 5000), dns)
	p, err := w.Listen(dns)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.WriteTo([]byte(dnsQuery), net.UDPAddrFromAddrPort(dns))
	eventually(t, "the names", func() error {
		got := lab.sites(kid)
		slices.Sort(got)
		if !slices.Equal(got, []string{"another.com", "example.com", "films.example"}) {
			return fmt.Errorf("%q", got)
		}
		return nil
	})
	if got := lab.sites(tab); got != nil {
		t.Errorf("written down for another device: %q", got)
	}
}

// TestHomeOwnWay: what this computer sends must not close an address to the
// devices, which would happen with a route of its own past the VPN.
func TestHomeOwnWay(t *testing.T) {
	self, web := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("1.1.1.1")
	s := homeState{set: true, now: homeLink{net: netip.MustParsePrefix("192.0.2.0/24"), self: self, vpn: 7, card: 5}}
	at := func(a netip.Addr, port uint16) netip.AddrPort { return netip.AddrPortFrom(a, port) }
	other := uint32(os.Getppid())
	for _, x := range []struct {
		pid      uint32
		from, to netip.AddrPort
		index    int
		special  bool
	}{
		{systemPID, at(self, 137), at(web, 137), 5, true}, // Windows wants the name of a site
		{other, at(self, 5000), at(web, 53), 5, true},     // a program bound to the card
		{other, at(self, 5000), at(web, 53), 0, false},    // it may have a rule
	} {
		w, special := s.ofOurs("udp", x.pid, x.from, x.to, x.index)
		if special != x.special || special && (w == nil || w == steer.Later) || len(s.out)+len(s.servers) > 0 {
			t.Errorf("%+v: %v, %v, past the VPN: %v", x, w, special, s.out)
		}
	}
	// A private address may belong to another VPN, and many others must not push
	// out the server of a VPN.
	if s.pastUs(netip.MustParseAddr("10.8.0.5"), true) != nil || len(s.servers) > 0 {
		t.Error("a route of our own to a private address")
	}
	s.servers = []netip.Addr{web}
	for i := range homeOut + 5 {
		s.pastUs(netip.AddrFrom4([4]byte{198, 51, byte(i >> 8), byte(i)}), false)
	}
	if _, l, _ := s.leaving(); len(l) > homeOut+homeServers || len(l) == 0 || l[0] != web {
		t.Errorf("%d addresses, the first is %v", len(l), l[0])
	}
}
