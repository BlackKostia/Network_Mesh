package home

import (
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
)

// The test starts itself in other networks.
func init() {
	f := strings.Fields(os.Getenv("NM_HOME_DO"))
	if len(f) == 0 {
		return
	}
	switch f[0] {
	case "serve": // says who it is and who asks
		answer := func(from net.Addr) []byte {
			host, _, _ := net.SplitHostPort(from.String())
			return []byte(f[1] + " " + host)
		}
		for _, port := range []string{"53", "80", "443"} {
			ln, err := net.Listen("tcp", ":"+port)
			if err != nil {
				fmt.Println(err)
				os.Exit(1)
			}
			go func() {
				for {
					c, err := ln.Accept()
					if err != nil {
						return
					}
					c.Write(answer(c.RemoteAddr()))
					c.Close()
				}
			}()
			l, _ := net.InterfaceAddrs()
			for _, a := range l { // or the answers come from another address
				c, err := net.ListenPacket("udp", net.JoinHostPort(a.(*net.IPNet).IP.String(), port))
				if err != nil {
					continue
				}
				go func() {
					b := make([]byte, 100)
					for {
						_, from, err := c.ReadFrom(b)
						if err != nil {
							return
						}
						c.WriteTo(answer(from), from)
					}
				}()
			}
		}
		fmt.Println("ready")
		time.Sleep(time.Hour)
	case "keep":
		tunnel = func(d string) bool { return strings.HasPrefix(d, "tun") }
		adapters = func(string) []string { return []string{"tun0"} }
		if err := RunService(); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
	case "open": // a site, as a browser does
		c, err := net.Dial("udp", "192.168.7.10:53")
		if err == nil {
			c.Write(question("ask." + f[1]))
			c, err = net.DialTimeout("tcp", "203.0.113.1:443", time.Second)
		}
		if err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		b := opening(f[1])
		c.Write(b[:200]) // in parts
		time.Sleep(50 * time.Millisecond)
		c.Write(b[200:])
		time.Sleep(50 * time.Millisecond)
	case "look":
		tunnel = func(d string) bool { return strings.HasPrefix(d, "tun") }
		n, err := Look()
		b, _ := json.Marshal(n)
		fmt.Print(string(b), err)
	default:
		c, err := net.DialTimeout(f[0], f[1], time.Second)
		if err == nil {
			c.SetDeadline(time.Now().Add(time.Second))
			if f[0] == "udp" {
				c.Write([]byte("x"))
			}
			b := make([]byte, 100)
			if n, _ := c.Read(b); n > 0 {
				fmt.Print(string(b[:n]))
				os.Exit(0)
			}
		}
		fmt.Print("no")
	}
	os.Exit(0)
}

// TestDevices needs root: it makes networks of its own and changes nothing
// else. nmh-lan is the router and the internet without the VPN, nmh-vpn the
// internet behind the VPN.
func TestDevices(t *testing.T) {
	if os.Geteuid() != 0 || exec.Command("ip", "netns", "add", "nmh-pc").Run() != nil {
		t.Skip("needs root")
	}
	t.Cleanup(func() { exec.Command("ip", "netns", "del", "nmh-pc").Run() })
	sh := func(format string, args ...any) string {
		t.Helper()
		line := fmt.Sprintf(format, args...)
		out, err := exec.Command("sh", "-c", line).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v: %s", line, err, out)
		}
		return string(out)
	}
	for _, ns := range []string{"nmh-lan", "nmh-vpn", "nmh-tv", "nmh-pad"} {
		sh("ip netns add %s", ns)
		t.Cleanup(func() { exec.Command("ip", "netns", "del", ns).Run() })
	}
	sh("ip -n nmh-lan link add br0 type bridge")
	for i, ns := range []string{"nmh-pc", "nmh-tv", "nmh-pad"} {
		sh("ip link add eth0 netns %s type veth peer name p%d netns nmh-lan", ns, i)
		sh("ip -n nmh-lan link set p%d master br0 up", i)
		sh("ip -n %s addr add 192.168.7.%d/24 dev eth0", ns, []int{10, 50, 51}[i])
		sh("ip -n %s link set lo up; ip -n %s link set eth0 up", ns, ns)
	}
	sh("ip -n nmh-lan addr add 192.168.7.1/24 dev br0; ip -n nmh-lan link set br0 up; ip -n nmh-lan link set lo up")
	sh("ip -n nmh-lan addr add 203.0.113.1/32 dev lo")
	sh("ip -n nmh-lan addr add 9.9.9.9/32 dev lo")
	vpnUp := func() {
		sh("ip link add tun0 netns nmh-pc type veth peer name tun0 netns nmh-vpn")
		sh("ip -n nmh-pc addr add 10.99.0.2/24 dev tun0; ip -n nmh-pc link set tun0 up")
		sh("ip -n nmh-vpn addr add 10.99.0.1/24 dev tun0; ip -n nmh-vpn link set tun0 up; ip -n nmh-vpn link set lo up")
		// As OpenVPN does it. The computer itself goes another way.
		sh("ip -n nmh-pc route add default via 10.99.0.1 dev tun0 table 77")
	}
	vpnUp()
	for _, a := range []string{"203.0.113.1/32", "9.9.9.9/32"} {
		sh("ip -n nmh-vpn addr add %s dev lo", a)
	}
	sh("ip -n nmh-pc route add default via 192.168.7.1")
	sh("ip -n nmh-tv route add default via 192.168.7.10")
	sh("ip -n nmh-pad route add default via 192.168.7.1")
	do := func(ns, what string) *exec.Cmd {
		c := exec.Command("ip", "netns", "exec", ns, os.Args[0])
		c.Env = append(os.Environ(), "NM_HOME_DO="+what)
		return c
	}
	for _, x := range [][2]string{{"nmh-lan", "direct"}, {"nmh-vpn", "vpn"}, {"nmh-tv", "tv"}} {
		srv := do(x[0], "serve "+x[1])
		r, _ := srv.StdoutPipe()
		if err := srv.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { srv.Process.Kill(); srv.Wait() })
		b := make([]byte, 100)
		if n, _ := r.Read(b); string(b[:n]) != "ready\n" {
			t.Fatalf("%s", b[:n])
		}
	}
	const site, names = "203.0.113.1:80", "192.168.7.10:53"
	check := func(when, ns, what, want string) {
		t.Helper()
		got, _ := do(ns, what).Output()
		if string(got) != want {
			t.Errorf("%s: %s, %s: %q, not %q", when, ns, what, got, want)
		}
	}
	sh("ip netns exec nmh-pc sysctl -qw net.ipv4.ip_forward=0") // it may be on here
	check("before", "nmh-tv", "tcp "+site, "no")
	check("before", "nmh-pc", "tcp "+site, "direct 192.168.7.10")

	look, _ := do("nmh-pc", "look").Output()
	if want := `{"mask":"255.255.255.0","gateway":"192.168.7.10","dns":"192.168.7.10","ip":"192.168.7.251"}<nil>`; string(look) != want {
		t.Errorf("%s", look)
	}

	// The service, with folders of its own.
	dir := t.TempDir()
	s := saved{VPN: "test", LAN: lan{Iface: "eth0", Prefix: netip.MustParsePrefix("192.168.7.10/24"), Router: netip.MustParseAddr("192.168.7.1")}, DNS: netip.MustParseAddr("192.168.7.10")}
	b, _ := json.Marshal(s)
	os.MkdirAll(dir+"/etc", 0o755)
	os.MkdirAll(dir+"/run", 0o755)
	os.WriteFile(dir+"/etc/home.json", b, 0o644)
	os.MkdirAll("/etc/network-mesh", 0o755)
	os.MkdirAll(runDir, 0o755)
	keep := exec.Command("ip", "netns", "exec", "nmh-pc", "sh", "-c", `mount --bind "$1/etc" /etc/network-mesh && mount --bind "$1/run" `+runDir+` && exec "$2"`, "sh", dir, os.Args[0])
	keep.Env = append(os.Environ(), "NM_HOME_DO=keep")
	keep.Stdout, keep.Stderr = os.Stdout, os.Stderr
	if err := keep.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { keep.Process.Kill(); keep.Wait() })
	state := func(want string) (st State) {
		t.Helper()
		for range 200 {
			b, _ := os.ReadFile(dir + "/run/state.json")
			st = State{}
			json.Unmarshal(b, &st)
			if st.Status == want {
				return st
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("the state is not %s: %+v", want, st)
		return
	}
	state(Works)
	works := func(when string) {
		t.Helper()
		check(when, "nmh-tv", "tcp "+site, "vpn 10.99.0.2")
		check(when, "nmh-tv", "udp "+site, "vpn 10.99.0.2")
		check(when, "nmh-tv", "udp "+names, "vpn 10.99.0.2")
		check(when, "nmh-tv", "tcp "+names, "vpn 10.99.0.2")
		check(when, "nmh-tv", "udp 9.9.9.9:53", "vpn 10.99.0.2")
	}
	works("on")
	check("on", "nmh-tv", "tcp 192.168.7.1:80", "direct 192.168.7.50") // at home
	check("on", "nmh-pad", "tcp "+site, "direct 192.168.7.51")
	check("on", "nmh-pc", "tcp "+site, "direct 192.168.7.10")
	time.Sleep(2500 * time.Millisecond)
	if st := state(Works); !slices.Equal(st.Devices, []Device{{"192.168.7.50", true}}) || st.Numbers.Gateway != "192.168.7.10" {
		t.Errorf("%+v", st)
	}
	// The other end of the VPN gets nowhere.
	sh("ip -n nmh-vpn route add 192.168.7.0/24 via 10.99.0.2")
	check("on", "nmh-vpn", "tcp 192.168.7.1:80", "no")
	sh("ip netns exec nmh-pc sysctl -qw net.ipv4.ip_forward=1") // as Docker does
	state(Works)
	time.Sleep(3 * time.Second)
	check("a computer that is a router", "nmh-pc", "tcp 192.168.7.50:80", "tv 192.168.7.10")
	check("a computer that is a router", "nmh-vpn", "tcp 192.168.7.50:80", "no")
	works("a computer that is a router")
	sh("ip netns exec nmh-pc sysctl -qw net.ipv4.conf.all.forwarding=0 net.ipv4.conf.default.forwarding=0")
	time.Sleep(3 * time.Second)
	works("no router any more")

	closed := func(when string) {
		t.Helper()
		for _, x := range []string{"tcp " + site, "udp " + site, "udp " + names, "tcp " + names, "udp 9.9.9.9:53"} {
			check(when, "nmh-tv", x, "no")
		}
	}
	sh("ip -n nmh-pc link del tun0")
	closed("the VPN has just dropped")
	state(Down)
	closed("the VPN is off")
	check("the VPN is off", "nmh-pc", "tcp "+site, "direct 192.168.7.10")

	os.WriteFile(dir+"/run/open", fmt.Appendf(nil, "%d\n", time.Now().Add(9*time.Second).Unix()), 0o644)
	state(Open)
	check("open", "nmh-tv", "tcp "+site, "direct 192.168.7.10")
	check("open", "nmh-tv", "udp "+names, "direct 192.168.7.10")
	state(Down)
	closed("closed again")

	vpnUp()
	state(Works)
	works("the VPN is back")

	// Another firewall that refuses by default, as ufw and Docker do.
	if exec.Command("ip", "netns", "exec", "nmh-pc", "iptables", "-P", "FORWARD", "DROP").Run() == nil {
		works("next to a firewall")
	} else {
		t.Log("no iptables here")
	}
	// Somebody removes all rules.
	sh("ip netns exec nmh-pc nft delete table ip %s; ip -n nmh-pc rule del pref %d", table, prefRule+1)
	time.Sleep(3 * time.Second)
	works("after the rules were lost")
	// Another VPN that takes everything, as wg-quick sets it up.
	for range 3 {
		sh("ip -n nmh-pc rule add not fwmark 51820 table 88; ip -n nmh-pc rule add table main suppress_prefixlength 0; ip -n nmh-pc route replace default via 192.168.7.1 table 88")
		time.Sleep(3 * time.Second)
		works("next to another VPN")
	}
	if n := strings.Count(sh("ip -n nmh-pc rule"), "iif eth0"); n != 2 {
		t.Errorf("%d rules for the devices", n)
	}
	sh("for i in 1 2 3; do ip -n nmh-pc rule del table 88; ip -n nmh-pc rule del table main suppress_prefixlength 0; done")

	// Another address of the computer, then another network.
	sh("ip -n nmh-pc addr add 192.168.7.11/24 dev eth0; ip -n nmh-pc addr del 192.168.7.10/24 dev eth0; ip -n nmh-pc addr add 192.168.7.11/24 dev eth0 2> /dev/null || true; ip -n nmh-pc route replace default via 192.168.7.1")
	time.Sleep(3 * time.Second)
	if st := state(Works); !st.Moved || st.Was != "192.168.7.10" || st.Numbers.Gateway != "192.168.7.11" {
		t.Errorf("%+v", st)
	}
	sh("ip -n nmh-tv route replace default via 192.168.7.11")
	check("another address", "nmh-tv", "tcp "+site, "vpn 10.99.0.2")
	sh("ip -n nmh-lan link set br0 address 02:00:00:00:00:99; ip -n nmh-pc neigh flush all; ip -n nmh-tv neigh flush all")
	do("nmh-pc", "tcp "+site).Run()
	state(Away)
	closed("away")
	if out := sh("ip -n nmh-pc rule; cat /dev/null; ip netns exec nmh-pc iptables -S FORWARD || true"); strings.Contains(out, fmt.Sprint(routing)) || strings.Contains(out, table) {
		t.Errorf("left over: %s", out)
	}
}

// TestWiFi has the devices in a network that the computer makes itself. Only
// the Wi-Fi of it is a cable here.
func TestWiFi(t *testing.T) {
	if os.Geteuid() != 0 || exec.Command("ip", "netns", "add", "nmw-pc").Run() != nil {
		t.Skip("needs root")
	}
	sh := func(line string) {
		t.Helper()
		if out, err := exec.Command("sh", "-c", line).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", line, err, out)
		}
	}
	t.Cleanup(func() { exec.Command("ip", "netns", "del", "nmw-pc").Run() })
	t.Cleanup(func() { exec.Command("ip", "netns", "del", "nmw-wg1").Run() })
	t.Cleanup(func() { exec.Command("ip", "netns", "del", "nmw-br-x").Run() })
	for _, ns := range []string{"nmw-lan", "nmw-vpn", "nmw-tv"} {
		sh("ip netns add " + ns)
		t.Cleanup(func() { exec.Command("ip", "netns", "del", ns).Run() })
	}
	sh(`ip link add eth0 netns nmw-pc type veth peer name eth0 netns nmw-lan; ip link add wlan0 netns nmw-pc type veth peer name wlan0 netns nmw-tv
for n in pc lan vpn tv; do ip -n nmw-$n link set lo up; done
for a in 203.0.113.1/32 9.9.9.9/32; do ip -n nmw-lan addr add $a dev lo; ip -n nmw-vpn addr add $a dev lo; done
ip -n nmw-lan addr add 192.168.7.1/24 dev eth0; ip -n nmw-lan link set eth0 up
ip -n nmw-pc addr add 192.168.7.10/24 dev eth0; ip -n nmw-pc link set eth0 up; ip -n nmw-pc route add default via 192.168.7.1
ip -n nmw-pc addr add 10.77.5.1/24 dev wlan0; ip -n nmw-pc link set wlan0 up
ip -n nmw-tv addr add 10.77.5.20/24 dev wlan0; ip -n nmw-tv link set wlan0 up; ip -n nmw-tv route add default via 10.77.5.1`)
	vpnUp := `ip link add tun0 netns nmw-pc type veth peer name tun0 netns nmw-vpn
ip -n nmw-pc addr add 10.99.0.2/24 dev tun0; ip -n nmw-pc link set tun0 up; ip -n nmw-vpn addr add 10.99.0.1/24 dev tun0; ip -n nmw-vpn link set tun0 up
ip -n nmw-pc route add default via 10.99.0.1 dev tun0 table 77`
	sh(vpnUp)
	do := func(ns, what string) *exec.Cmd {
		c := exec.Command("ip", "netns", "exec", ns, os.Args[0])
		c.Env = append(os.Environ(), "NM_HOME_DO="+what)
		return c
	}
	for _, x := range [][2]string{{"nmw-lan", "direct"}, {"nmw-vpn", "vpn"}, {"nmw-pc", "own"}} { // the last one is the name server of NetworkManager
		srv := do(x[0], "serve "+x[1])
		r, _ := srv.StdoutPipe()
		if err := srv.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { srv.Process.Kill(); srv.Wait() })
		b := make([]byte, 100)
		if n, _ := r.Read(b); string(b[:n]) != "ready\n" {
			t.Fatalf("%s", b[:n])
		}
	}
	check := func(when, what, want string) {
		t.Helper()
		if got, _ := do("nmw-tv", what).Output(); string(got) != want {
			t.Errorf("%s: %s: %q, not %q", when, what, got, want)
		}
	}
	check("before", "udp 10.77.5.1:53", "own 10.77.5.20")

	dir := t.TempDir()
	b, _ := json.Marshal(saved{VPN: "test", WiFi: true, LAN: lan{Iface: "wlan0", Prefix: netip.MustParsePrefix("10.77.5.1/24")}, DNS: netip.MustParseAddr("10.77.5.1")})
	os.MkdirAll(dir+"/etc", 0o755)
	os.MkdirAll(dir+"/run", 0o755)
	os.WriteFile(dir+"/etc/home.json", b, 0o644)
	os.MkdirAll("/etc/network-mesh", 0o755)
	os.MkdirAll(runDir, 0o755)
	keep := exec.Command("ip", "netns", "exec", "nmw-pc", "sh", "-c", `mount --bind "$1/etc" /etc/network-mesh && mount --bind "$1/run" `+runDir+` && exec "$2"`, "sh", dir, os.Args[0])
	keep.Env = append(os.Environ(), "NM_HOME_DO=keep")
	keep.Stdout, keep.Stderr = os.Stdout, os.Stderr
	if err := keep.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { keep.Process.Kill(); keep.Wait() })
	state := func(want string) (st State) {
		t.Helper()
		for range 200 {
			b, _ := os.ReadFile(dir + "/run/state.json")
			st = State{}
			json.Unmarshal(b, &st)
			if st.Status == want {
				return st
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("the state is not %s: %+v", want, st)
		return
	}
	const site, names = "203.0.113.1:80", "10.77.5.1:53"
	works := func(when string) {
		t.Helper()
		for _, x := range []string{"tcp " + site, "udp " + site, "udp " + names, "tcp " + names, "udp 9.9.9.9:53"} {
			check(when, x, "vpn 10.99.0.2")
		}
	}
	closed := func(when string) {
		t.Helper()
		for _, x := range []string{"tcp " + site, "udp " + site, "udp " + names, "tcp " + names, "udp 9.9.9.9:53"} {
			check(when, x, "no")
		}
	}
	if st := state(Works); !st.WiFi || st.Numbers != nil {
		t.Errorf("%+v", st)
	}
	works("on")
	sh("ip netns exec nmw-pc sysctl -qw net.ipv4.ip_forward=1") // as NetworkManager does
	time.Sleep(3 * time.Second)
	works("a computer that is a router")
	// That was for this network, so nobody else may use it.
	check("the home network", "tcp 192.168.7.1:80", "no")
	sh("ip -n nmw-vpn route add 192.168.7.0/24 via 10.99.0.2; ip -n nmw-lan route add 10.99.0.0/24 via 192.168.7.10")
	if got, _ := do("nmw-vpn", "tcp 192.168.7.1:80").Output(); string(got) != "no" {
		t.Errorf("from behind the VPN into the home network: %q", got)
	}
	// Another VPN, which comes later, and a bridge of Docker.
	sh(`ip netns add nmw-wg1; ip netns add nmw-br-x
ip link add wg1 netns nmw-pc type veth peer name eth0 netns nmw-wg1; ip -n nmw-pc addr add 10.98.0.1/24 dev wg1; ip -n nmw-pc link set wg1 up
ip -n nmw-pc link add br-x type bridge; ip link add v0 netns nmw-pc type veth peer name eth0 netns nmw-br-x; ip -n nmw-pc link set v0 master br-x up; ip -n nmw-pc addr add 10.97.0.1/24 dev br-x; ip -n nmw-pc link set br-x up
for n in wg1:98 br-x:97; do d=${n%:*}; a=${n#*:}; ip -n nmw-$d addr add 10.$a.0.2/24 dev eth0; ip -n nmw-$d link set eth0 up; ip -n nmw-$d route add default via 10.$a.0.1; ip -n nmw-lan route add 10.$a.0.0/24 via 192.168.7.10; done`)
	time.Sleep(3 * time.Second)
	for ns, want := range map[string]string{"nmw-wg1": "no", "nmw-br-x": "direct 10.97.0.2"} {
		if got, _ := do(ns, "tcp 192.168.7.1:80").Output(); string(got) != want {
			t.Errorf("%s into the home network: %q, not %q", ns, got, want)
		}
	}
	sh("ip -n nmw-pc link del tun0")
	closed("the VPN has just dropped")
	state(Down)
	closed("the VPN is off")
	os.WriteFile(dir+"/run/open", fmt.Appendf(nil, "%d\n", time.Now().Add(9*time.Second).Unix()), 0o644)
	state(Open)
	check("open", "tcp "+site, "direct 192.168.7.10")
	check("open", "udp "+names, "direct 192.168.7.10")
	check("open, the home network", "tcp 192.168.7.1:80", "no")
	state(Down)
	closed("closed again")
	sh(vpnUp)
	state(Works)
	works("the VPN is back")
	sh("ip -n nmw-pc link set wlan0 down")
	state(NoWiFi)
	sh("ip -n nmw-pc link set wlan0 up")
	state(Works)
	works("the Wi-Fi is back")

	// Before the service runs there is only the table that closes everything.
	keep.Process.Kill()
	os.WriteFile(dir+"/closed.nft", []byte((saved{WiFi: true, LAN: lan{Iface: "wlan0", Prefix: netip.MustParsePrefix("10.77.5.1/24")}}).closed()), 0o600)
	sh("ip netns exec nmw-pc nft -f " + dir + "/closed.nft")
	closed("only the table")
}

func TestLocked(t *testing.T) {
	const list = "1: FLOCK  ADVISORY  WRITE 812 00:1a:1234 0 EOF\n2: FLOCK  ADVISORY  READ 9 00:1a:77 0 EOF\n3: POSIX  ADVISORY  WRITE 9 00:1a:78 0 EOF\n"
	if !locked(list, 1234) || locked(list, 234) || locked(list, 77) || locked(list, 78) {
		t.Error("the list of locks is read wrong")
	}
}

func TestRules(t *testing.T) {
	n := now{lan: lan{"eth0", netip.MustParsePrefix("192.168.7.10/24"), netip.MustParseAddr("192.168.7.1"), ""}, ok: true, dev: "tun0", dns: PublicDNS}
	was := bridged
	defer func() { bridged = was }()
	const through = `oifname "tsmany0" accept`
	bridged = func(string) bool { return false }
	if strings.Contains(rules(n, true), through) {
		t.Error("devices reach the networks of the program without a bridge")
	}
	bridged = func(d string) bool { return d == "eth0" }
	if !strings.Contains(rules(n, true), through) {
		t.Error("a bridge is closed")
	}
}

func TestBusy(t *testing.T) {
	own := netip.MustParseAddr("192.168.7.10")
	for line, want := range map[string]bool{
		"0: 0A07A8C0:0035 00000000:0000 07 0": true,
		"0: 00000000:0035 00000000:0000 0A 0": true,
		"0: 3500007F:0035 00000000:0000 07 0": false,
		"0: 0A07A8C0:0036 00000000:0000 07 0": false,
	} {
		if busy(line, own) != want {
			t.Error(line)
		}
	}
}
