package router

import (
	"context"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestOpenWrtOpen looks where connections go that a device had open before the
// way changed. The router of the lab has flow offloading on. OPENWRT_STREAM is
// a command:
//   - "open" opens connections from the device, "ways" prints where their
//     packets come out now, such as "wan0:tcp wg0:udp" (wg0 is the VPN). It
//     leaves out empty resets with the router's own TTL: the router sends one to
//     a server that goes on with a connection which the router has forgotten.
//   - "quiet" opens one that is silent until "poke".
//   - "six" tries every kind of new packet with IPv6 and prints "out" if one
//     came to the internet, "shut" if not, and "slow" if the device had to wait
//     for the refusal.
func TestOpenWrtOpen(t *testing.T) {
	host, stream, file := os.Getenv("OPENWRT_LAB"), os.Getenv("OPENWRT_STREAM"), os.Getenv("OPENWRT_VPN")
	if host == "" || stream == "" || file == "" {
		t.Skip("OPENWRT_LAB, OPENWRT_STREAM or OPENWRT_VPN is not set")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	w, err := ParseWireGuard(string(b))
	if err != nil {
		t.Fatal(err)
	}
	do := func(what string) string {
		out, _ := exec.Command("sh", "-c", stream+" "+what).Output()
		return strings.TrimSpace(string(out))
	}
	defer do("close")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	x, err := Open(ctx, &Login{Kind: "openwrt", Host: host, Password: os.Getenv("OPENWRT_PASSWORD")})
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	is := func(when, want string) {
		t.Helper()
		for i := range 3 { // an answer may open the fast path again a little later
			if got := do("ways"); got != want {
				t.Errorf("%s (%d): %q, want %q", when, i, got, want)
				return
			}
		}
		t.Logf("%s: %q", when, want)
	}
	six := func(when, want string) {
		t.Helper()
		if got := do("six"); got != want {
			t.Errorf("IPv6, %s: %q, want %q", when, got, want)
		} else {
			t.Logf("IPv6, %s: %q", when, got)
		}
	}
	// quiet has a connection that both sides leave silent for longer than an
	// address is known, and then the server sends something: "out" means that the
	// device answered past the VPN.
	quiet := func(known, want string, way, back func()) {
		t.Helper()
		defer func(was string) { wrtKnown = was }(wrtKnown)
		wrtKnown = known
		do("quiet")
		way()
		time.Sleep(12 * time.Second)
		got := do("poke")
		back()
		if got != want {
			t.Errorf("a silent connection, addresses known for %s: %q, want %q", known, got, want)
		} else {
			t.Logf("a silent connection, addresses known for %s: %q", known, got)
		}
	}
	const direct, vpn = "wan0:tcp wan0:udp wan0:tcp6", "wg0:tcp wg0:udp"
	g, v, tv := x.(Gateway), x.(Tunnel), MAC(os.Getenv("OPENWRT_CLIENT"))
	pause := func() { t.Helper(); _, err := x.Block(ctx, Client{MAC: tv}, time.Time{}); must(err) }
	resume := func() { t.Helper(); must(x.Unblock(ctx, Client{MAC: tv}, "")) }
	fast := func() {
		s, err := x.(*openwrt).run("grep -c OFFLOAD /proc/net/nf_conntrack; true", "")
		t.Logf("on the fast path: %s, %v", strings.TrimSpace(s), err)
	}
	must(g.Back(ctx))
	must(v.Disconnect(ctx))
	th := Through{MAC: os.Getenv("OPENWRT_PC"), IP: netip.MustParseAddr("192.168.1.249"), DNS: netip.MustParseAddr("9.9.9.9"), Devices: []string{tv}}

	do("open")
	is("at first", direct)
	six("at first", "out")
	fast()
	must(g.Send(ctx, th, time.Minute))
	is("through the computer", "")
	_, err = x.(*openwrt).run("fw4 -q reload", "")
	must(err)
	is("the firewall is loaded again", "")
	six("through the computer", "shut")
	must(g.Back(ctx))
	do("open")
	is("back", direct)
	six("back", "out")
	th.Devices = nil
	must(g.Send(ctx, th, time.Minute))
	is("all through the computer", "")

	// A paused device keeps to the router.
	pause()
	th.Except = []string{tv}
	must(g.Send(ctx, th, time.Minute))
	do("open")
	is("paused, all others through the computer", "")
	resume()
	do("open")
	is("no pause, all others through the computer", direct)
	pause()
	must(g.Back(ctx))
	do("open")
	is("back during a pause", "")
	resume()
	do("open")
	is("no pause", direct)

	must(v.Connect(ctx, w, Members{tv}, 10*time.Minute))
	// Whether these go on through the VPN or stop does not matter.
	if got := do("ways"); strings.Contains(got, "wan0") {
		t.Errorf("the VPN, connections from before: %q", got)
	}
	do("open")
	is("the VPN", vpn)
	fast()
	_, err = x.(*openwrt).run("fw4 -q reload", "")
	must(err)
	is("the VPN, the firewall is loaded again", vpn)
	six("the VPN", "shut")
	pause()
	is("the VPN, a pause", "")
	do("open")
	is("the VPN, opened during a pause", "")
	resume()
	do("open")
	is("the VPN after a pause", vpn)
	_, err = x.(*openwrt).run("ifdown "+wrtVPN, "")
	must(err)
	is("the interface is down", "")
	do("open")
	is("opened while the interface is down", "")
	_, err = x.(*openwrt).run("ifup "+wrtVPN+"; sleep 5", "")
	must(err)
	do("open")
	is("the interface is up", vpn)
	pause()
	must(v.Disconnect(ctx))
	do("open")
	is("the end of the VPN during a pause", "")
	resume()
	do("open")
	is("at the end", direct)
	six("at the end", "out")
	do("close")
	// The first shows that the test sees a leak.
	send, connect := func() { th.Except, th.Devices = nil, []string{tv}; must(g.Send(ctx, th, time.Minute)) }, func() { must(v.Connect(ctx, w, Members{tv}, 10*time.Minute)) }
	for _, x := range [][2]string{{"5s", "out"}, {wrtKnown, "shut"}} {
		quiet(x[0], x[1], send, func() { must(g.Back(ctx)) })
		quiet(x[0], x[1], connect, func() { must(v.Disconnect(ctx)) })
		quiet(x[0], x[1], pause, resume)
	}
}
