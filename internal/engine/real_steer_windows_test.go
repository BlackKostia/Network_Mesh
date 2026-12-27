package engine

import (
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wgconn "github.com/tailscale/wireguard-go/conn"
	"github.com/tailscale/wireguard-go/device"
	"github.com/tailscale/wireguard-go/tun/netstack"
	"tailscale.com/types/key"

	"network-mesh/internal/config"
	"network-mesh/internal/vpn"
)

// Copies of this file play the programs that have rules.
func init() {
	do := os.Getenv("NM_REAL_DO")
	if do == "" {
		return
	}
	for _, d := range strings.Fields(do) {
		network, addr, _ := strings.Cut(d, "/")
		fmt.Println(asProgram(network, addr))
	}
	os.Exit(0)
}

const dnsQuery = "\x12\x34\x01\x00\x00\x01\x00\x00\x00\x00\x00\x00\x07example\x03com\x00\x00\x01\x00\x01"

// asProgram says who answers: a VPN by its name, a device, or the real server.
func asProgram(network, addr string) string {
	c, err := net.DialTimeout(network, addr, 4*time.Second)
	if err != nil {
		return "nothing"
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	q := "GET / HTTP/1.0\r\nHost: one.one.one.one\r\n\r\n"
	if network == "udp" {
		q = dnsQuery
	}
	io.WriteString(c, q)
	b := make([]byte, 1500)
	n, err := c.Read(b)
	s := string(b[:n])
	switch {
	case err != nil:
		return "nothing"
	case strings.HasPrefix(s, "HTTP") || strings.HasPrefix(s, dnsQuery[:2]):
		return "direct"
	}
	who, _, _ := strings.Cut(s, " ")
	return who
}

// wholeVPN is a WireGuard connection as providers hand it out: it takes the
// whole internet. Its other end answers for 1.1.1.1 with its name.
func wholeVPN(t *testing.T, name, network string) {
	t.Helper()
	mine, theirs := key.NewNode(), key.NewNode()
	ip := netip.MustParseAddr("1.1.1.1")
	tun, stack, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr(network + ".2"), ip}, nil, 1420)
	if err != nil {
		t.Fatal(err)
	}
	myPort, port := freeUDPPort(t), freeUDPPort(t)
	dev := device.NewDevice(tun, wgconn.NewDefaultBind(), device.NewLogger(device.LogLevelError, name+" peer: "))
	t.Cleanup(dev.Close)
	if err := dev.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=%d\npublic_key=%s\nallowed_ip=0.0.0.0/0\nendpoint=127.0.0.1:%d\n",
		hexKey(theirs.Raw32()), port, hexKey(mine.Public().Raw32()), myPort)); err != nil {
		t.Fatal(err)
	}
	if err := dev.Up(); err != nil {
		t.Fatal(err)
	}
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
	file := filepath.Join(t.TempDir(), name+".conf")
	conf := fmt.Sprintf("[Interface]\nPrivateKey = %s\nListenPort = %d\nAddress = %s.1/24\n\n[Peer]\nPublicKey = %s\nAllowedIPs = 0.0.0.0/0\nEndpoint = 127.0.0.1:%d\nPersistentKeepalive = 5\n",
		b64(mine.Raw32()), myPort, network, b64(theirs.Public().Raw32()), port)
	if err := os.WriteFile(file, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	helper := func(args ...string) {
		t.Helper()
		// As vpn.Import does, which would start this test instead of the program.
		if out, err := exec.Command(realExe(t), append([]string{"helper", "vpn"}, args...)...).CombinedOutput(); err != nil {
			t.Errorf("%v: %v: %s", args, err, out)
		}
	}
	helper("add", file)
	t.Cleanup(func() { helper("remove", "wg:"+name) })
}

// TestRealSteer sends programs through two VPNs at once, each of which takes
// the whole internet, and turns off one thing after another.
func TestRealSteer(t *testing.T) {
	exe := realExe(t)
	wholeVPN(t, "nm-one", "10.71.0")
	wholeVPN(t, "nm-two", "10.72.0")
	l := realLab(t)
	a := newApp(t, l)

	image, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	put := func(parts ...string) string {
		file := filepath.Join(append([]string{dir}, parts...)...)
		os.MkdirAll(filepath.Dir(file), 0o755)
		if err := os.WriteFile(file, image, 0o755); err != nil {
			t.Fatal(err)
		}
		return file
	}
	// A launcher that starts another file, as some programs have.
	one, inner := put("Програма один", "Update.exe"), put("Програма один", "app-1.0", "one.exe")
	two, three, other := put("two", "two.exe"), put("three", "three.exe"), put("other", "other.exe")
	// Some installers make a link to the current version.
	link := filepath.Join(dir, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, filepath.Dir(two)).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	run := func(file, do string) string {
		c := exec.Command(file)
		c.Env = append(os.Environ(), "NM_REAL_DO="+do)
		out, err := c.CombinedOutput()
		if err != nil {
			return err.Error()
		}
		return strings.Join(strings.Fields(string(out)), " ")
	}
	const internet = "tcp/1.1.1.1:80 udp/1.1.1.1:53"
	is := func(when, file, do, want string) {
		t.Helper()
		got := ""
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
			if got = run(file, do); got == want {
				break
			}
		}
		if got != want {
			t.Errorf("%s: %s gets %q, want %q", when, filepath.Base(file), got, want)
		}
	}
	// never makes sure that nothing gets out for a while.
	never := func(when, file string) {
		t.Helper()
		for range 3 {
			if got := run(file, internet); got != "nothing nothing" {
				t.Errorf("%s: %s gets %q", when, filepath.Base(file), got)
			}
		}
	}
	rule := func(id, file, net string, direct bool) string {
		t.Helper()
		var saved struct{ ID string }
		a.must("program/save", config.Program{ID: id, Name: filepath.Base(file), Command: `"` + file + `" --start x`, Net: net, Direct: direct}, &saved)
		return saved.ID
	}
	state := func(when, id, want string) {
		t.Helper()
		eventually(t, "the rule is "+want+" "+when, func() error {
			for _, p := range a.state().Programs {
				if p.ID == id {
					if p.State != want {
						return fmt.Errorf("%+v", p)
					}
					return nil
				}
			}
			return fmt.Errorf("no rule %s", id)
		})
	}

	is("at first", one, internet, "direct direct")
	first, second := rule("", one, "wg:nm-one", false), rule("", filepath.Join(link, "two.exe"), "wg:nm-two", false)
	state("before the administrator agreed", first, "permit")
	is("before the administrator agreed", one, internet, "direct direct")
	a.run("permit")
	state("while the VPN is off", first, "waiting")
	never("while the VPN is off", one)
	never("while the VPN is off", two)
	is("while the VPN is off", other, internet, "direct direct")

	// Another configuration of the same user knows nothing of these rules.
	a.kill()
	b := &app{t: t, exe: a.exe, dir: filepath.Join(t.TempDir(), "another")}
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b.start()
	defer b.kill()
	eventually(t, "the other copy runs", func() error { return b.call("state", nil, new(State)) })
	time.Sleep(8 * time.Second)
	never("while another copy runs", one)
	is("while another copy runs", other, internet, "direct direct")
	b.kill()
	a.start()
	a.ready()
	state("after another copy ran", first, "waiting")
	never("after another copy ran", one)
	// The folder of the rules may be gone, so any copy can free the programs,
	// but only with the administrator.
	b.run("permit")
	is("after the administrator took the rules away", one, internet, "direct direct")
	a.run("permit")
	state("with the rules again", first, "waiting")
	never("with the rules again", one)

	set := func(id string, on bool) {
		t.Helper()
		if err := vpn.Set(exe, id, on); err != nil {
			t.Fatal(err)
		}
	}
	set("wg:nm-one", true)
	defer vpn.Set(exe, "wg:nm-one", false) // may be off already
	state("while a VPN takes everything", first, "greedy")
	is("while a VPN takes everything", other, internet, "nm-one nm-one")
	for range 3 { // its routes must stay, whatever comes first
		set("wg:nm-one", false)
		state("after the VPN was turned off", first, "waiting")
		is("after the VPN was turned off", other, internet, "direct direct")
		set("wg:nm-one", true)
		state("when a VPN takes everything again", first, "greedy")
		time.Sleep(5 * time.Second)
		is("when a VPN takes everything again", other, internet, "nm-one nm-one")
	}
	set("wg:nm-two", true)
	defer vpn.Set(exe, "wg:nm-two", false) // may be off already
	eventually(t, "the app sees two that want everything", func() error {
		c := a.state().Conflicts
		if !slices.ContainsFunc(c, func(c Conflict) bool { return c.Kind == "default" }) {
			return fmt.Errorf("%+v", c)
		}
		return nil
	})
	t.Log("two that take everything:", run(other, internet))
	for _, id := range []string{"wg:nm-one", "wg:nm-two"} {
		start := time.Now()
		if err := vpn.SetOnly(exe, id, true); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s only for chosen programs after %v", id, time.Since(start))
		if v := vpn.Find(nil).VPNs; !slices.ContainsFunc(v, func(v vpn.VPN) bool { return v.ID == id && v.On && v.Only }) {
			t.Errorf("%+v", v)
		}
	}
	state("with two VPNs", first, "on")
	all := func(when string) {
		t.Helper()
		is(when, one, internet, "nm-one nm-one")
		is(when, inner, internet, "nm-one nm-one")
		is(when, two, internet, "nm-two nm-two")
		is(when, other, internet, "direct direct")
	}
	all("with two VPNs")
	eventually(t, "the conflict is over", func() error {
		if c := a.state().Conflicts; len(c) > 0 {
			return fmt.Errorf("%+v", c)
		}
		return nil
	})
	if _, err := net.LookupHost("github.com"); err != nil {
		t.Error("names: ", err)
	}
	t.Log(shell("ping -n 1 1.1.1.1; tracert -d -h 3 -w 500 1.1.1.1; Get-NetRoute -AddressFamily IPv4 | Where-Object RouteMetric -ge 0 | Sort-Object ifIndex | Format-Table -AutoSize DestinationPrefix,NextHop,RouteMetric,InterfaceAlias | Out-String"))

	set("wg:nm-one", false)
	never("after the VPN has dropped", one)
	is("after the VPN of another has dropped", two, internet, "nm-two nm-two")
	set("wg:nm-one", true)
	all("after the VPN is back")

	a.kill()
	never("without the app", one)
	never("without the app", two)
	is("without the app", other, internet, "direct direct")
	// The program updates itself meanwhile.
	newer := put("Програма один", "app-1.1", "one.exe")
	time.Sleep(12 * time.Second)
	never("a new version without the app", newer)
	a.start()
	a.ready()
	all("after the app is back")
	is("after the app is back", newer, internet, "nm-one nm-one")

	// Another network for the same program, without asking again.
	rule(first, one, "wg:nm-two", false)
	is("after a change", one, internet, "nm-two nm-two")

	third := rule("", three, "h", false)
	a.run("permit")
	state("in Tailscale", third, "on")
	var nas string
	for _, p := range a.state().Profiles {
		for _, d := range p.Peers {
			if p.ID == "h" && d.Name == "nas" && len(d.IPs) > 0 {
				nas = d.IPs[0]
			}
		}
	}
	is("in Tailscale", three, "tcp/"+nas+":80 udp/"+nas+":53", "home-nas udp")
	never("in Tailscale, other sites closed", three)
	rule(third, three, "h", true)
	is("in Tailscale, other sites open", three, internet, "direct direct")

	a.must("program/remove", map[string]string{"id": first}, nil)
	is("after its rule is gone", one, internet, "direct direct")
	is("after a rule of another is gone", two, internet, "nm-two nm-two")
	a.must("program/remove", map[string]string{"id": second}, nil)
	a.must("program/remove", map[string]string{"id": third}, nil)
	is("after all rules are gone", two, internet, "direct direct")
	a.run("permit")
	if out := shell("Get-NetAdapter -IncludeHidden | Where-Object Name -like 'tsmany*' | Format-Table Name"); out != "" {
		t.Error(out)
	}
	if out := shell("netsh wfp show filters file=- | Select-String 'Network_Mesh: ' | Select-Object -First 3 | Out-String"); strings.Contains(out, "Network_Mesh: ") {
		t.Error(out)
	}
	if err := vpn.SetOnly(exe, "wg:nm-one", false); err != nil {
		t.Error(err)
	}
	set("wg:nm-two", false)
	is("a VPN for everything again", other, internet, "nm-one nm-one")
}
