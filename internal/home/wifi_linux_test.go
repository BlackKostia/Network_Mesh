package home

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestWiFiNames(t *testing.T) {
	for name, want := range map[string]error{"": ErrWiFiName, "Дім": nil, strings.Repeat("д", 17): ErrWiFiName, "a\nb": ErrWiFiName} {
		if err := checkWiFi(name, "12345678"); err != want {
			t.Errorf("%q: %v", name, err)
		}
	}
	for password, want := range map[string]error{"1234567": ErrWiFiPassword, "пароль12": ErrWiFiPassword, newPassword(): nil} {
		if err := checkWiFi("a", password); err != want {
			t.Errorf("%q: %v", password, err)
		}
	}
}

// TestRealWiFi needs root, NetworkManager with a Wi-Fi adapter such as one of
// mac80211_hwsim, and the network namespace "sta". NM_WIFI_LAB is a command that
// has another adapter there join the network with the name and the password that
// follow.
func TestRealWiFi(t *testing.T) {
	join := os.Getenv("NM_WIFI_LAB")
	if join == "" {
		t.Skip("NM_WIFI_LAB is not set")
	}
	sh := func(line string) {
		t.Helper()
		if out, err := exec.Command("sh", "-c", line).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", line, err, out)
		}
	}
	w, err := LookWiFi()
	if err != nil || w.State != WiFiReady || w.Made {
		t.Fatalf("%+v, %v", w, err)
	}
	t.Logf("%+v", w)
	sh("nmcli radio wifi off; sleep 1")
	if w, err := LookWiFi(); err != nil || w.State != WiFiOff {
		t.Errorf("%+v, %v", w, err)
	}
	sh("nmcli radio wifi on; sleep 2")
	const name, password = `Дім; "два"`, `pa:ss,w\ord1`
	iface, err := PrepareWiFi(context.Background(), name, password)
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveWiFi()
	time.Sleep(2 * time.Second)
	if w, err := LookWiFi(); err != nil || w.Made {
		t.Errorf("it started before its rules: %+v, %v", w, err)
	}
	os.WriteFile("/proc/sys/net/ipv4/ip_forward", []byte("0"), 0o644)
	bus, err := dbus.SystemBus()
	if err != nil {
		t.Fatal(err)
	}
	n := nm{bus}
	if _, err := n.prepared("lo"); err != ErrNoWiFi {
		t.Errorf("an adapter without Wi-Fi: %v", err)
	}
	l, err := n.prepared(iface)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.raise(l); err != nil {
		t.Fatal(err)
	}
	if out, _ := exec.Command("nmcli", "-g", "connection.autoconnect", "connection", "show", nmWiFi).Output(); string(out) != "yes\n" {
		t.Errorf("it does not start with the system: %q", out)
	}
	if w, err := LookWiFi(); err != nil || !w.Made || w.Name != name || w.Password != password || w.QR == "" {
		t.Errorf("%+v, %v", w, err)
	}
	if x, ok := made(iface); !ok || x.Prefix != l.Prefix {
		t.Fatalf("%+v, not %+v", x, l)
	}
	if out, err := exec.Command("sh", "-c", join+` "$1" "$2"`, "sh", name, password).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	sh(`ip netns add nmw-vpn; ip -n nmw-vpn link set lo up; ip -n nmw-vpn addr add 203.0.113.1/32 dev lo; ip -n nmw-vpn addr add 9.9.9.9/32 dev lo
ip link add tun0 type veth peer name tun0 netns nmw-vpn; ip addr add 10.99.0.2/24 dev tun0; ip link set tun0 up; ip -n nmw-vpn addr add 10.99.0.1/24 dev tun0; ip -n nmw-vpn link set tun0 up
ip route add default via 10.99.0.1 dev tun0 table 77`)
	do := func(ns, what string) *exec.Cmd {
		c := exec.Command("ip", "netns", "exec", ns, os.Args[0])
		c.Env = append(os.Environ(), "NM_HOME_DO="+what)
		return c
	}
	srv := do("nmw-vpn", "serve vpn")
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Process.Kill()
	b, _ := json.Marshal(saved{VPN: "test", WiFi: true, LAN: l, DNS: l.Prefix.Addr()})
	os.MkdirAll("/etc/network-mesh", 0o755)
	os.MkdirAll(runDir, 0o755)
	os.WriteFile(savedFile, b, 0o644)
	defer remove()
	keep := exec.Command(os.Args[0])
	keep.Env, keep.Stdout, keep.Stderr = append(os.Environ(), "NM_HOME_DO=keep"), os.Stdout, os.Stderr
	if err := keep.Start(); err != nil {
		t.Fatal(err)
	}
	defer keep.Process.Kill()
	time.Sleep(4 * time.Second)
	b, _ = os.ReadFile(stateFile)
	t.Logf("%s", b)
	names := "udp " + l.Prefix.Addr().String() + ":53"
	check := func(when, want string) {
		t.Helper()
		for _, what := range []string{"tcp 203.0.113.1:80", names, "udp 9.9.9.9:53"} {
			if got, _ := do("sta", what).Output(); string(got) != want {
				t.Errorf("%s: %s: %q, not %q", when, what, got, want)
			}
		}
	}
	check("on", "vpn 10.99.0.2")
	// The device takes an address of IPv6 by itself and names this computer as
	// the way out, which has IPv6 and passes it on.
	sh(`ip -n nmw-vpn addr add 2001:db8:99::1/64 dev tun0 nodad; ip -n nmw-vpn -6 route add 2001:db8:77::/64 via 2001:db8:99::2; ip addr add 2001:db8:99::2/64 dev tun0 nodad
sysctl -qw net.ipv6.conf.all.forwarding=1; d=$(ip -n sta -o link | grep -o 'wlan[0-9]*' | head -1); ip -n sta addr add 2001:db8:77::2/64 dev $d nodad
ip -n sta -6 route replace default via 2001:db8:77::1; ip -n sta -6 neigh replace 2001:db8:77::1 lladdr $(cat /sys/class/net/` + iface + `/address) dev $d`)
	six := func() string { b, _ := do("sta", "tcp [2001:db8:99::1]:80").Output(); return string(b) }
	if out, _ := exec.Command("sh", "-c", "nft list ruleset | grep -A20 nm-shared").Output(); len(out) > 0 {
		t.Logf("%s", out)
	}
	if got := six(); got != "no" {
		t.Errorf("IPv6: %q", got)
	}
	// Were it not for the setting of the network and the firewall of
	// NetworkManager, the packet would pass.
	sh("nft list tables | grep nm-shared | while read -r _ f t; do nft delete table $f $t; done")
	sh("sysctl -qw net.ipv6.conf." + iface + ".disable_ipv6=0; ip addr add 2001:db8:77::1/64 dev " + iface + " nodad; sleep 1")
	if got := six(); got != "vpn 2001:db8:77::2" {
		t.Errorf("the test of IPv6 proves nothing: %q", got)
		out, _ := exec.Command("sh", "-c", "nft list ruleset; ip -6 addr; ip -6 route; ip -6 neigh; sysctl net.ipv6.conf."+iface+"; ip -n sta -6 route; ip -n sta -6 neigh; ip -n nmw-vpn -6 route").CombinedOutput()
		t.Logf("%s", out)
	}
	sh("sysctl -qw net.ipv6.conf." + iface + ".disable_ipv6=1 net.ipv6.conf.all.forwarding=0")
	sh("ip link del tun0")
	check("the VPN has dropped", "no")
	if b, _ := os.ReadFile("/proc/sys/net/ipv4/ip_forward"); string(b) != "1\n" {
		t.Errorf("NetworkManager does not need forwarding: %s", b)
	}
	if err := endWiFi(saved{WiFi: true, LAN: l}); err != nil {
		t.Error(err)
	}
	if b, _ := os.ReadFile("/proc/sys/net/ipv4/ip_forward"); string(b) != "0\n" {
		t.Errorf("forwarding stays on: %s, %+v", b, ip("link", "show", "type", "bridge"))
	}
	if _, ok := made(iface); ok {
		t.Error("the network is still there")
	}
}
