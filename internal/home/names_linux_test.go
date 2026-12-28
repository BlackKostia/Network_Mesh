package home

import (
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// opening is what a browser sends first to a site.
func opening(site string) []byte {
	a, b := net.Pipe()
	go tls.Client(a, &tls.Config{ServerName: site}).Handshake()
	head := make([]byte, 5)
	io.ReadFull(b, head)
	rest := make([]byte, binary.BigEndian.Uint16(head[3:]))
	io.ReadFull(b, rest)
	a.Close()
	return append(head, rest...)
}

func question(site string) []byte {
	q := []byte{1, 2, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0}
	for _, l := range strings.Split(site, ".") {
		q = append(append(q, byte(len(l))), l...)
	}
	return append(q, 0, 0, 1, 0, 1)
}

// TestDirect sends a television through the computer without a VPN, although
// there is one, and reads what it opens.
func TestDirect(t *testing.T) {
	if os.Geteuid() != 0 || exec.Command("ip", "netns", "add", "nmd-pc").Run() != nil {
		t.Skip("needs root")
	}
	t.Cleanup(func() { exec.Command("ip", "netns", "del", "nmd-pc").Run() })
	sh := func(line string) {
		t.Helper()
		if out, err := exec.Command("sh", "-c", line).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", line, err, out)
		}
	}
	for _, ns := range []string{"nmd-lan", "nmd-vpn", "nmd-tv", "nmd-pad"} {
		sh("ip netns add " + ns)
		t.Cleanup(func() { exec.Command("ip", "netns", "del", ns).Run() })
	}
	sh(`ip netns exec nmd-pc sysctl -qw net.ipv4.ip_forward=0
ip -n nmd-lan link add br0 type bridge
i=0; for n in pc:10 tv:50 pad:51; do d=nmd-${n%:*}; i=$((i+1))
ip link add eth0 netns $d type veth peer name p$i netns nmd-lan; ip -n nmd-lan link set p$i master br0 up
ip -n $d addr add 192.168.7.${n#*:}/24 dev eth0; ip -n $d link set lo up; ip -n $d link set eth0 up; done
ip -n nmd-lan addr add 192.168.7.1/24 dev br0; ip -n nmd-lan link set br0 up; ip -n nmd-lan link set lo up; ip -n nmd-lan addr add 203.0.113.1/32 dev lo
ip link add tun0 netns nmd-pc type veth peer name tun0 netns nmd-vpn
ip -n nmd-pc addr add 10.99.0.2/24 dev tun0; ip -n nmd-pc link set tun0 up; ip -n nmd-vpn addr add 10.99.0.1/24 dev tun0; ip -n nmd-vpn link set tun0 up; ip -n nmd-vpn link set lo up
ip -n nmd-vpn addr add 203.0.113.1/32 dev lo; ip -n nmd-vpn route add 192.168.7.0/24 via 10.99.0.2
ip -n nmd-pc route add default via 192.168.7.1; ip -n nmd-tv route add default via 192.168.7.10; ip -n nmd-pad route add default via 192.168.7.10`)
	do := func(ns, what string) *exec.Cmd {
		c := exec.Command("ip", "netns", "exec", ns, os.Args[0])
		c.Env = append(os.Environ(), "NM_HOME_DO="+what)
		return c
	}
	for _, x := range [][2]string{{"nmd-lan", "direct"}, {"nmd-vpn", "vpn"}} {
		srv := do(x[0], "serve "+x[1])
		r, _ := srv.StdoutPipe()
		if err := srv.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { srv.Process.Kill(); srv.Wait() })
		if n, _ := r.Read(make([]byte, 100)); n != 6 {
			t.Fatal("no server")
		}
	}
	check := func(when, ns, what, want string) {
		t.Helper()
		if got, _ := do(ns, what).Output(); string(got) != want {
			t.Errorf("%s: %s, %s: %q, not %q", when, ns, what, got, want)
		}
	}
	dir := t.TempDir()
	os.MkdirAll(dir+"/etc", 0o755)
	os.MkdirAll(dir+"/run", 0o755)
	os.MkdirAll("/etc/network-mesh", 0o755)
	os.MkdirAll(runDir, 0o755)
	s := saved{VPN: Direct, LAN: lan{Iface: "eth0", Prefix: netip.MustParsePrefix("192.168.7.10/24"), Router: netip.MustParseAddr("192.168.7.1")}, DNS: netip.MustParseAddr("192.168.7.10")}
	b, _ := json.Marshal(s)
	os.WriteFile(dir+"/etc/home.json", b, 0o644)
	keep := exec.Command("ip", "netns", "exec", "nmd-pc", "sh", "-c", `mount --bind "$1/etc" /etc/network-mesh && mount --bind "$1/run" `+runDir+` && exec "$2"`, "sh", dir, os.Args[0])
	keep.Env = append(os.Environ(), "NM_HOME_DO=keep")
	keep.Stdout, keep.Stderr = os.Stdout, os.Stderr
	if err := keep.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { keep.Process.Kill(); keep.Wait() })
	wait := func(what string, ok func() bool) {
		t.Helper()
		for range 150 {
			if ok() {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("not in time: " + what)
	}
	state := func() (st State) {
		b, _ := os.ReadFile(dir + "/run/state.json")
		json.Unmarshal(b, &st)
		return st
	}
	wait("the service", func() bool { return state().Status == Works })
	const site = "203.0.113.1:80"
	for _, what := range []string{"tcp " + site, "udp " + site, "udp 192.168.7.10:53", "tcp 192.168.7.10:53"} {
		check("on", "nmd-tv", what, "direct 192.168.7.10")
	}
	check("on", "nmd-pc", "tcp "+site, "direct 192.168.7.10")
	check("from the VPN", "nmd-vpn", "tcp 192.168.7.1:80", "no")
	sh("ip -n nmd-lan route add 10.99.0.0/24 via 192.168.7.10")
	check("into the VPN", "nmd-tv", "tcp 10.99.0.1:80", "no")
	wait("the television in the list", func() bool { d := state().Devices; return len(d) == 1 && d[0].Works })

	open := func(ns, site string) {
		t.Helper()
		c := do(ns, "open "+site)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%s: %s", err, out)
		}
	}
	lines := func() string { b, _ := os.ReadFile(dir + "/run/names"); return string(b) }
	open("nmd-tv", "early.example")
	mac, _ := exec.Command("ip", "netns", "exec", "nmd-tv", "cat", "/sys/class/net/eth0/address").Output()
	tv := strings.TrimSpace(string(mac))
	b, _ = json.Marshal(watched{Names: []string{tv}, User: 65534})
	os.WriteFile(dir+"/etc/home-names.json", b, 0o644)
	wait("the permission", func() bool { return len(state().Names) == 1 })
	wanted := dir + "/run/names-wanted"
	wait("the file for the sign of life", func() bool { _, err := os.Stat(wanted); return err == nil })
	time.Sleep(2500 * time.Millisecond)
	open("nmd-tv", "unwanted.example")
	time.Sleep(300 * time.Millisecond)
	if lines() != "" {
		t.Errorf("it reads although no program is there: %q", lines())
	}
	os.Chtimes(wanted, time.Time{}, time.Now())
	time.Sleep(2500 * time.Millisecond) // it looks every two seconds
	open("nmd-tv", "films.example")
	open("nmd-pad", "private.example")
	wait("the names", func() bool { return strings.Count(lines(), "\n") >= 2 })
	got := lines()
	for _, want := range []string{tv + " films.example\n", tv + " ask.films.example\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
	if strings.Contains(got, "private") || strings.Contains(got, "early") {
		t.Errorf("too much: %q", got)
	}
	if fi, err := os.Stat(dir + "/run/names"); err != nil || fi.Mode().Perm() != 0o600 || !strings.Contains(fmt.Sprint(fi.Sys()), " 65534 ") {
		t.Errorf("%v %+v", err, fi)
	}
	os.Remove(dir + "/etc/home-names.json")
	open("nmd-tv", "between.example")
	wait("the end of reading", func() bool { return len(state().Names) == 0 && lines() == "" })
	open("nmd-tv", "late.example")
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(lines(), "late") {
		t.Error("it still reads")
	}
	check("on", "nmd-tv", "tcp "+site, "direct 192.168.7.10")
}
