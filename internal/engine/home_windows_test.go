package engine

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"testing"
	"time"
)

// TestHomeNames reads the names of sites in what a device sends through the
// computer without a VPN.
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
	s := homeState{set: true, visits: v, now: homeLink{net: netip.MustParsePrefix("192.0.2.0/24"), lan: lo, direct: true}}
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
		if !slices.Equal(got, []string{"example.com", "films.example"}) {
			return fmt.Errorf("%q", got)
		}
		return nil
	})
	if got := lab.sites(tab); got != nil {
		t.Errorf("written down for another device: %q", got)
	}
}
