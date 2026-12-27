package lock

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"network-mesh/internal/vpn"
)

// The test starts itself in other networks.
func init() {
	do := os.Getenv("NM_LOCK_DO")
	if do == "" {
		return
	}
	words := strings.Fields(do)
	if words[0] == "serve" {
		for _, port := range []string{"53", "80", "443", "853", "51820"} {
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
					c.Write([]byte("hi"))
					c.Close()
				}
			}()
		}
		for _, port := range []int{53, 80, 443, 51820} {
			// One socket for each address, or the answers come from another one.
			l, _ := net.InterfaceAddrs()
			for _, a := range l {
				c, err := net.ListenUDP("udp", &net.UDPAddr{IP: a.(*net.IPNet).IP, Port: port})
				if err != nil {
					continue
				}
				go func() {
					b := make([]byte, 1500)
					for {
						_, from, err := c.ReadFromUDP(b)
						if err != nil {
							return
						}
						c.WriteToUDP([]byte("hi"), from)
					}
				}()
			}
		}
		fmt.Println("ready")
		time.Sleep(time.Hour)
	}
	say := []byte("x")
	if len(words) > 2 { // a question about a name
		say = make([]byte, 12)
		for _, l := range strings.Split(words[2], ".") {
			say = append(append(say, byte(len(l))), l...)
		}
		say = append(say, 0, 0, 1, 0, 1)
		if len(words) > 3 { // and something that nobody asks for
			say = append(say, words[3]...)
		}
	}
	c, err := net.DialTimeout(words[0], words[1], 700*time.Millisecond)
	if err == nil {
		c.SetDeadline(time.Now().Add(700 * time.Millisecond))
		if words[0] == "udp" {
			c.Write(say)
		}
		b := make([]byte, 10)
		var n int
		if n, err = c.Read(b); n > 0 {
			fmt.Print(string(b[:n]))
			os.Exit(0)
		}
	}
	fmt.Print("no")
	os.Exit(0)
}

func at(ips ...string) (out []seen) {
	for _, ip := range ips {
		out = append(out, seen{IP: netip.MustParseAddr(ip)})
	}
	return out
}

// TestRules needs root: it makes networks of its own and changes nothing else.
func TestRules(t *testing.T) {
	if os.Geteuid() != 0 || exec.Command("ip", "netns", "add", "nmlock-in").Run() != nil {
		t.Skip("needs root")
	}
	sh := func(line string) {
		t.Helper()
		if out, err := exec.Command("sh", "-c", line).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", line, err, out)
		}
	}
	t.Cleanup(func() { exec.Command("ip", "netns", "del", "nmlock-in").Run() })
	sh("ip netns add nmlock-out")
	t.Cleanup(func() { exec.Command("ip", "netns", "del", "nmlock-out").Run() })
	_, err := os.Stat("/proc/sys/net/ipv6")
	v6 := err == nil
	in, out := "ip -n nmlock-in ", "ip -n nmlock-out "
	sh("ip link add eth0 netns nmlock-in type veth peer name eth0 netns nmlock-out")
	sh("ip link add tun0 netns nmlock-in type veth peer name tun0 netns nmlock-out")
	for _, a := range []string{"addr add 192.168.7.%d/24 dev eth0", "addr add fd07::%d/64 dev eth0 nodad", "addr add 10.99.0.%d/24 dev tun0", "link set eth0 up", "link set tun0 up", "link set lo up"} {
		if !v6 && strings.Contains(a, "::") {
			continue
		}
		one, two := a, a
		if strings.Contains(a, "%d") {
			one, two = fmt.Sprintf(a, 2), fmt.Sprintf(a, 1)
		}
		sh(in + one)
		sh(out + two)
	}
	for _, a := range []string{"198.51.100.1/32", "198.51.100.2/32", "203.0.113.1/32", "2001:db8::1/128", "2001:db8::2/128"} {
		if v6 || !strings.Contains(a, ":") {
			sh(out + "addr add " + a + " dev lo")
		}
	}
	sh(in + "route add default via 192.168.7.1")
	if v6 {
		sh(in + "-6 route add default via fd07::1")
	}
	sh(in + "route add 203.0.113.1 via 10.99.0.1")
	do := func(ns, what string) *exec.Cmd {
		c := exec.Command("ip", "netns", "exec", ns, os.Args[0])
		c.Env = append(os.Environ(), "NM_LOCK_DO="+what)
		return c
	}
	srv := do("nmlock-out", "serve")
	r, _ := srv.StdoutPipe()
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Process.Kill(); srv.Wait() })
	b := make([]byte, 100)
	if n, _ := r.Read(b); string(b[:n]) != "ready\n" {
		t.Fatalf("%s", b[:n])
	}
	check := func(when string, open bool, l ...string) {
		t.Helper()
		for _, what := range l {
			if !v6 && strings.Contains(what, "::") {
				continue
			}
			got, _ := do("nmlock-in", what).Output()
			if want := map[bool]string{true: "hi", false: "no"}[open]; string(got) != want {
				t.Errorf("%s: %s gets %s", when, what, got)
			}
		}
	}
	var dns []netip.Addr
	load := func(s saved, open time.Duration) {
		t.Helper()
		c := exec.Command("ip", "netns", "exec", "nmlock-in", "nft", "-f", "-")
		c.Stdin = strings.NewReader(rules(s, open, dns))
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s\n%s", err, out, rules(s, open, dns))
		}
	}

	const long = "a-server-with-a-long-name.of-a.provider.example"
	s := saved{Known: []known{{Devs: []string{"tun*"}, Servers: []end{
		{vpn.Server{Host: long, Port: 51820, Proto: "udp"}, at("198.51.100.1", "2001:db8::1")},
		{vpn.Server{Host: "198.51.100.1", Port: 443, Proto: "tcp"}, at("198.51.100.1")},
	}}}}
	direct := []string{"tcp 198.51.100.2:80", "udp 198.51.100.2:443", "tcp 198.51.100.1:80", "udp 198.51.100.1:443", "tcp 198.51.100.1:51820", "tcp [2001:db8::2]:443", "udp [2001:db8::2]:51820",
		"udp 192.168.7.1:53 site.example", "udp 192.168.7.1:53 x." + long, "udp 192.168.7.1:53 " + long + ".evil.example", "tcp 192.168.7.1:53", "tcp 192.168.7.1:853", "udp 198.51.100.2:53 site.example"}
	allowed := []string{"udp 198.51.100.1:51820", "tcp 198.51.100.1:443", "udp [2001:db8::1]:51820", // the servers
		"tcp 203.0.113.1:80", "udp 203.0.113.1:53 site.example", // through the VPN
		"tcp 192.168.7.1:80", "udp 192.168.7.1:80", "tcp [fd07::1]:80", // at home
		"udp 192.168.7.1:53 " + long, "udp 192.168.7.1:53 " + strings.ToUpper(long)} // the name of the server
	check("without the rules", true, append(direct, allowed...)...)
	load(s, 0)
	check("closed", false, append(direct, "udp 192.168.7.1:53 "+long+" "+strings.Repeat("x", 60))...)
	check("closed", true, allowed...)
	load(s, 6*time.Second)
	check("open for a while", true, direct[:3]...)
	check("open for a while", true, allowed[:2]...)
	time.Sleep(6 * time.Second)
	check("closed again by itself", false, direct...)
	check("closed again by itself", true, allowed...)
	dns = []netip.Addr{netip.MustParseAddr("192.168.7.1")}
	load(s, 0)
	check("one name server", true, "udp 192.168.7.1:53 "+long)
	check("one name server", false, "udp 198.51.100.2:53 "+long)
	sh(in + "link set tun0 down")
	check("the VPN is off", false, "tcp 203.0.113.1:80", "udp 203.0.113.1:53 site.example")
	check("the VPN is off", true, allowed[:3]...)
}
