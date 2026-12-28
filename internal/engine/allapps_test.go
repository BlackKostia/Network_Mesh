package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"network-mesh/internal/config"
	"network-mesh/internal/netsetup"
)

func TestBook(t *testing.T) {
	dir := t.TempDir()
	pool := netip.MustParsePrefix("198.18.0.0/16")
	b := openBook(dir, pool)
	seen := map[netip.Addr]target{}
	for i := range 3000 { // many hashes meet
		w := target{Net: fmt.Sprint("n", i%3), Node: fmt.Sprint(i)}
		ip := b.address(w)
		if _, dup := seen[ip]; dup || !b.usable(ip) {
			t.Fatalf("%v got %v", w, ip)
		}
		seen[ip] = w
	}
	b.save()
	again := openBook(dir, pool)
	for ip, w := range seen {
		if got := again.address(w); got != ip {
			t.Fatalf("%v moved from %v to %v", w, ip, got)
		}
	}
	again.tidy([]string{"n0"})
	if n := len(again.byIP); n != 1000 {
		t.Errorf("%d addresses are left", n)
	}
	for i := range maxHosts + 50 {
		again.address(target{Net: "n0", Host: fmt.Sprint(i)})
	}
	if again.hosts != maxHosts || len(again.byIP) != 1000+maxHosts {
		t.Errorf("%d hosts, %d addresses", again.hosts, len(again.byIP))
	}
	if other := openBook(dir, netip.MustParsePrefix("10.214.0.0/16")); len(other.byIP) != 0 {
		t.Error("addresses of another network were kept")
	}
	var none *book
	none.save()
	if _, ok := none.find(target{}); ok || none.address(target{}).IsValid() {
		t.Error("a nil book is not empty")
	}
}

func TestDomains(t *testing.T) {
	c := config.Default()
	c.Settings.PoolNet = "198.18.0.0/16"
	c.Profiles = []config.Profile{{ID: "a", LastSuffix: "tail1.ts.net"}, {ID: "b", LastSuffix: "mesh.example.com"}}
	c.Sites = []config.Site{{Host: "git.example.com", AllApps: true}, {Host: "only.browser.com"}, {Host: "10.1.1.1", AllApps: true}}
	want := []string{"18.198.in-addr.arpa", "git.example.com", "mesh.example.com", "tail1.ts.net", "ts.net", "tsm"}
	if got := domains(c); !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	if ip, ok := parseReverse("4.3.18.198.in-addr.arpa"); !ok || ip.String() != "198.18.3.4" {
		t.Error(ip)
	}
}

func question(t *testing.T, m *Manager, name string, kind dnsmessage.Type) (code dnsmessage.RCode, answer string) {
	t.Helper()
	q := dnsmessage.Message{Header: dnsmessage.Header{ID: 7, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name + "."), Type: kind, Class: dnsmessage.ClassINET}}}
	b, err := q.Pack()
	if err != nil {
		t.Fatal(err)
	}
	var r dnsmessage.Message
	if err := r.Unpack(m.answer(t.Context(), b, false)); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if !r.Response || r.ID != 7 {
		t.Errorf("%s: bad header %+v", name, r.Header)
	}
	for _, a := range r.Answers {
		switch v := a.Body.(type) {
		case *dnsmessage.AResource:
			answer += netip.AddrFrom4(v.A).String()
		case *dnsmessage.PTRResource:
			answer += v.PTR.String()
		}
	}
	return r.RCode, answer
}

// TestNames needs no rights: the book and the answers work without an adapter.
func TestNames(t *testing.T) {
	l := newLab(t)
	l.work.device(t, "nas") // the same short name as in the other network
	m := newManager(t, l, t.TempDir())
	waitOn(t, m, 3, "w")
	waitOn(t, m, 2, "h")
	update(t, m, func(c *config.Config) {
		c.Settings.AllApps, c.Settings.PoolNet, c.Settings.VirtualNet = true, "198.18.0.0/16", "10.213.77.0/24"
		c.Sites = []config.Site{{ID: "s", URL: "http://git.example.com", Profile: "h", AllApps: true, Enabled: true}}
	})
	m.mu.Lock()
	m.book = openBook(m.dir, netip.MustParsePrefix("198.18.0.0/16"))
	b := m.book
	m.mu.Unlock()
	a := func(name string) string {
		t.Helper()
		code, ip := question(t, m, name, dnsmessage.TypeA)
		if code != 0 {
			return code.String()
		}
		return ip
	}
	work, home := a("nas.work-net.ts.net"), a("nas.home-net.ts.net")
	if work == home || !strings.HasPrefix(work, "198.18.") || !strings.HasPrefix(home, "198.18.") {
		t.Fatalf("nas is %q and %q", work, home)
	}
	for name, want := range map[string]string{
		"nas.home.tsm": home, "NAS.Work.tsm": work, "nas.tsm": work, "router.tsm": a("router.home-net.ts.net"),
		"nope.tsm": "RCodeNameError", "nas.nowhere.tsm": "RCodeNameError", "nope.home-net.ts.net": "RCodeNameError",
		"check-1.tsm": "10.213.77.254",
	} {
		if got := a(name); got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
	if code, ip := question(t, m, "nas.home-net.ts.net", dnsmessage.TypeAAAA); code != 0 || ip != "" {
		t.Errorf("AAAA: %v %q", code, ip)
	}
	rev := strings.Split(home, ".")
	slices.Reverse(rev)
	if _, name := question(t, m, strings.Join(rev, ".")+".in-addr.arpa", dnsmessage.TypePTR); name != "nas.home-net.ts.net." {
		t.Errorf("reverse name is %q", name)
	}
	// A device behind a router, by its address and the name of the network.
	lan := a("10.77.0.8.home.tsm")
	if !strings.HasPrefix(lan, "198.18.") || a("10.77.0.8.work.tsm") != "RCodeNameError" {
		t.Errorf("behind the router: %q", lan)
	}
	dial := func(ip string, port uint16) func() (string, error) {
		return func() (string, error) {
			w, ok := b.lookup(netip.MustParseAddr(ip))
			if !ok {
				return "", ErrNotInNetwork
			}
			return ask(m.dialTarget(t.Context(), "tcp", w, port))
		}
	}
	expect(t, "device", "home-nas hi", dial(home, 80))
	expect(t, "behind the router", "lan-10.77.0.8:22 hi", dial(lan, 22))
	if _, err := dial(work, 80)(); err == nil {
		t.Error("the wrong nas answers")
	}
	if ip := a("git.example.com"); !strings.HasPrefix(ip, "198.18.") {
		t.Errorf("site is %q", ip)
	}
	// Off here: the name must not lead anywhere by accident.
	update(t, m, func(c *config.Config) { c.Profile("h").Enabled = false })
	eventually(t, "the network is off", func() error {
		if got := a("nas.home.tsm"); got != "RCodeServerFailure" {
			return fmt.Errorf("got %q", got)
		}
		return nil
	})
	if _, err := dial(home, 80)(); err == nil {
		t.Error("a network that is off answers")
	}
}

// TestAllApps changes the network of the machine, so it runs only on request,
// as root, and in a network with systemd-resolved and other VPNs.
func TestAllApps(t *testing.T) {
	if os.Getenv("TSMANY_ALLAPPS_TEST") == "" || os.Geteuid() != 0 {
		t.Skip("set TSMANY_ALLAPPS_TEST=1 and run as root")
	}
	sh := func(line string) string {
		out, _ := exec.Command("sh", "-c", line).CombinedOutput()
		return strings.TrimSpace(string(out))
	}
	// others is everything that must stay as it was.
	others := func() string {
		out := sh("python3 /tmp/apps/probe.py")
		for _, ip := range strings.Fields("1.1.1.1 10.1.2.3 10.8.0.9 10.20.0.5 10.30.0.7 10.147.17.9 100.64.0.9 100.99.1.1 172.16.5.5 192.168.77.40 198.51.100.7 203.0.113.9") {
			out += "\n" + strings.ReplaceAll(sh("ip route get "+ip), "\n", " ")
		}
		return out
	}
	apply := func(p netsetup.Plan) {
		t.Helper()
		b, _ := json.Marshal(p)
		if err := netsetup.Helper(bytes.NewReader(b)); err != nil {
			t.Fatal(err)
		}
	}
	defer apply(netsetup.Plan{})
	before := others()
	rules := sh("ip rule; ip route show table all; resolvectl domain")
	t.Logf("before:\n%s", before)

	l := newLab(t)
	m := newManager(t, l, t.TempDir())
	waitOn(t, m, 2, "w", "h")
	if err := m.SetAllApps(true, false); err != nil {
		t.Fatal(err)
	}
	if s := m.State(); s.AllApps.State != "permit" || !s.Net.Pending {
		t.Fatalf("%+v", s.AllApps)
	}
	t.Logf("%+v", m.State().Net.Plan)
	apply(m.State().Net.Plan)
	m.Refresh()
	dial := func(network, addr string) func() (string, error) {
		return func() (string, error) {
			var d net.Dialer
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			return ask(d.DialContext(ctx, network, addr))
		}
	}
	works := func() {
		t.Helper()
		expect(t, "names", "on ok ", func() (string, error) {
			s := m.State().AllApps
			return s.State + " " + s.Names + " " + s.Error, nil
		})
		expect(t, "full name", "home-nas hi", dial("tcp", "nas.home-net.ts.net:80"))
		expect(t, "another port", "home-nas-81 hi", dial("tcp", "nas.home.tsm:81"))
		// Whether "server" alone works depends on the lab's /etc/resolv.conf, and
		// the app has to notice.
		expect(t, "short name", "work-server hi", func() (string, error) {
			got, err := dial("tcp", "server:80")()
			if err != nil && m.State().AllApps.NoShort {
				return dial("tcp", "server.tsm:80")()
			}
			return got, err
		})
		expect(t, "behind a router", "lan-10.77.0.8:22 hi", dial("tcp", "10.77.0.8.home.tsm:22"))
		expect(t, "udp", "udp hi", dial("udp", "nas.home-net.ts.net:53"))
	}
	works()
	if out := sh("getent hosts nas.tsm; ping -c1 -W5 nas.tsm; curl -sm5 http0.9://nas.tsm; echo"); !strings.Contains(out, "1 received") {
		t.Error(out)
	} else {
		t.Log(out)
	}
	if now := others(); now != before {
		t.Errorf("something else changed:\n%s", now)
	}
	t.Log(sh("ip rule; resolvectl status tsmany0; cat /tmp/apps/resolved.log | tail -5"))

	// Another program with an exit node takes everything.
	sh("ip route add default dev tailscale0 table 52")
	works()
	sh("ip route del default dev tailscale0 table 52")

	// Off and on again, without the administrator.
	plan := m.State().Net.Plan
	if err := m.SetAllApps(false, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "off", func() error {
		if _, err := dial("tcp", "nas.home-net.ts.net:80")(); err == nil {
			return fmt.Errorf("still works")
		}
		return nil
	})
	if s := m.State(); s.Net.Pending || !s.AllApps.Ready || !s.Net.Plan.Equal(plan) {
		t.Errorf("off: %+v", s.AllApps)
	}
	// The official client may be connected to the same network.
	expect(t, "the other client answers now", "100.64.0.77", func() (string, error) {
		return sh("sleep 1; resolvectl flush-caches; getent ahostsv4 nas.home-net.ts.net | head -1 | cut -d' ' -f1"), nil
	})
	if now := others(); now != before {
		t.Errorf("something else changed after turning off:\n%s", now)
	}
	if err := m.SetAllApps(true, false); err != nil {
		t.Fatal(err)
	}
	works()

	if err := m.SetAllApps(false, true); err != nil {
		t.Fatal(err)
	}
	if !m.State().Net.Pending {
		t.Error("removing does not ask")
	}
	apply(m.State().Net.Plan)
	if now := sh("ip rule; ip route show table all; resolvectl domain"); now != rules {
		t.Errorf("left behind:\n%s\nbefore:\n%s", now, rules)
	}
}

// A device that has only an IPv6 address in its network gets an IPv4 address of
// ours like every other, so programs need no IPv6 for it.
func TestOnlyIPv6(t *testing.T) {
	l := newLab(t)
	n := l.home.control.Node(l.home.nodeKey(t, "nas")).Clone()
	four := func(p netip.Prefix) bool { return p.Addr().Is4() }
	n.Addresses, n.AllowedIPs = slices.DeleteFunc(n.Addresses, four), slices.DeleteFunc(n.AllowedIPs, four)
	l.home.control.UpdateNode(n)
	m := newManager(t, l, t.TempDir())
	waitOn(t, m, 2, "h")
	pool := netip.MustParsePrefix("198.18.0.0/16")
	update(t, m, func(c *config.Config) {
		c.Settings.AllApps, c.Settings.PoolNet, c.Settings.VirtualNet = true, pool.String(), "10.213.77.0/24"
	})
	m.mu.Lock()
	m.book = openBook(m.dir, pool)
	b := m.book
	m.mu.Unlock()
	code, ip := question(t, m, "nas.home.tsm", dnsmessage.TypeA)
	addr, err := netip.ParseAddr(ip)
	if code != 0 || err != nil || !pool.Contains(addr) {
		t.Fatalf("%v %q", code, ip)
	}
	w, _ := b.lookup(addr)
	c, real, err := m.locate(t.Context(), w)
	if err != nil || !real.Is6() {
		t.Fatalf("%v %v", real, err)
	}
	expect(t, "device", "home-nas hi", func() (string, error) { return ask(m.dialTarget(t.Context(), "tcp", w, 80)) })
	if res, err := c.ping(t.Context(), real); err != nil || res.Err != "" {
		t.Errorf("ping: %v %+v", err, res)
	}
}
