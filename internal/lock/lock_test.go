package lock

import (
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"network-mesh/internal/vpn"
)

func TestMerge(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	a, b, c := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2"), netip.MustParseAddr("192.0.2.3")
	ips := func(l []seen) (out []netip.Addr) {
		for _, s := range l {
			out = append(out, s.IP)
		}
		return out
	}
	l := merge(nil, []netip.Addr{b, a, b}, now)
	if !slices.Equal(ips(l), []netip.Addr{a, b}) {
		t.Errorf("first: %v", l)
	}
	if again := merge(l, []netip.Addr{a, b}, now.Add(time.Minute)); !slices.Equal(again, l) {
		t.Errorf("the same answer changes something: %v", again)
	}
	l = merge(l, []netip.Addr{c}, now.Add(23*time.Hour))
	if len(l) != 3 {
		t.Errorf("another answer: %v", l)
	}
	// Without an answer, everything stays, however long that takes.
	if l = merge(l, nil, now.Add(99*time.Hour)); len(l) != 3 {
		t.Errorf("no answer: %v", l)
	}
	if l = merge(l, []netip.Addr{b}, now.Add(25*time.Hour)); !slices.Equal(ips(l), []netip.Addr{b, c}) {
		t.Errorf("after a day: %v", l)
	}
	var many []netip.Addr
	for i := range 100 {
		many = append(many, netip.AddrFrom4([4]byte{198, 51, 100, byte(i)}))
	}
	if l = merge(l, many, now.Add(26*time.Hour)); len(l) != maxIPs {
		t.Errorf("%d addresses", len(l))
	}
}

func TestRequest(t *testing.T) {
	servers := []vpn.Server{{Host: "vpn.example", Port: 443, Proto: "tcp"}}
	b, _ := json.Marshal(servers)
	s, err := request([]string{"wg:b", "", "ovpn:a", string(b), "wg:b", ""})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.VPNs, []string{"ovpn:a", "wg:b"}) || len(s.Known) != 2 || !s.Known[0].Pinned || s.Known[1].Pinned || s.Marks["ovpn:a"] != mark(servers) {
		t.Errorf("%+v", s)
	}
	// Everybody can read what is written of it, and servers are not for everybody.
	if b, _ := json.Marshal(s); strings.Contains(string(b), "vpn.example") {
		t.Errorf("%s", b)
	}
	for _, bad := range []string{"[]", "x", `[{"host":"a b","port":1,"proto":"udp"}]`, `[{"host":"a","port":0,"proto":"udp"}]`, `[{"host":"a","port":1,"proto":"icmp"}]`,
		"[" + strings.Repeat(`{"host":"a","port":1,"proto":"udp"},`, maxServers) + `{"host":"a","port":1,"proto":"udp"}]`} {
		if _, err := request([]string{"ovpn:a", bad}); err == nil {
			t.Errorf("took %.60s", bad)
		}
	}
	if _, err := request([]string{"wg:b"}); err == nil {
		t.Error("took half of a request")
	}
}

// What the administrator has agreed to stays, whatever the file says now.
func TestPinned(t *testing.T) {
	s, err := request([]string{"ovpn:a", `[{"host":"one.example","port":443,"proto":"tcp"},{"host":"192.0.2.9","port":1194,"proto":"udp"}]`})
	if err != nil {
		t.Fatal(err)
	}
	asked := 0
	ip := netip.MustParseAddr("192.0.2.1")
	out, _, err := look(t.Context(), s, func(_ context.Context, name string) []netip.Addr {
		asked++
		if name != "one.example." {
			t.Errorf("asks for %s", name)
		}
		return []netip.Addr{ip}
	})
	if err != nil || asked != 1 {
		t.Fatalf("%v, %d questions", err, asked)
	}
	d := out.doors()
	if len(d) != 2 || d[0].proto != "tcp" || !slices.Equal(d[0].ips, []netip.Addr{ip}) || d[1].port != 1194 {
		t.Errorf("%+v", d)
	}
}
