package engine

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"network-mesh/internal/home"
	"network-mesh/internal/vpn"
)

// TestRealHome shares a VPN with a device in a home network that it makes
// itself.
func TestRealHome(t *testing.T) {
	exe := realExe(t)
	const id = "wg:nm-home"
	wholeVPN(t, "nm-home", "10.75.0", "")
	sh := func(line string) {
		t.Helper()
		if out := shell(line); strings.HasSuffix(out, "]") {
			t.Fatalf("%s: %s", line, out)
		}
	}
	sh(`sudo sh -e -c '
ip link add br-home type bridge
ip addr add 192.168.77.10/24 dev br-home
ip link set br-home up
for x in tv:50 router:1; do
  n=${x%:*}
  ip netns add nm-$n
  ip link add nm-$n type veth peer name eth0 netns nm-$n
  ip link set nm-$n master br-home up
  ip -n nm-$n addr add 192.168.77.${x#*:}/24 dev eth0
  ip -n nm-$n link set eth0 up
done
ip -n nm-tv route add default via 192.168.77.10
ip netns exec nm-router sysctl -qw net.ipv4.ip_forward=1
sysctl -qw net.ipv4.ip_forward=0
ip route add default via 192.168.77.1 dev br-home metric 1'`)
	// The real way out of this machine, which would be its first network at home.
	real := strings.Join(strings.Fields(shell("ip -4 route show default | grep -v br-home")), " ")
	sh("sudo ip route del " + real)
	t.Cleanup(func() { shell("sudo ip netns del nm-tv; sudo ip netns del nm-router; sudo ip link del br-home") })
	ask := func() string {
		return shell("sudo ip netns exec nm-tv timeout 4 bash -c 'exec 3<> /dev/tcp/1.1.1.1/80; echo GET >&3; head -c 7 <&3' 2> /dev/null || true")
	}
	is := func(when, want string) {
		t.Helper()
		got := ""
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
			if got = ask(); got == want {
				t.Logf("%s: %q", when, got)
				return
			}
		}
		t.Errorf("%s: %q, want %q\n%s", when, got, want, shell("sudo nft list ruleset; ip rule; ip route show table all; sudo journalctl --no-pager -n 20 -u network-mesh-home"))
	}
	state := func(when, want string) (s home.State) {
		t.Helper()
		eventually(t, when+": "+want, func() error {
			if s = home.Get(); s.Status != want {
				return fmt.Errorf("%+v", s)
			}
			return nil
		})
		return s
	}
	set := func(on bool) {
		t.Helper()
		if err := vpn.Set(exe, id, on); err != nil {
			t.Fatal(err)
		}
	}
	if err := home.Set(exe, id, ""); err == nil {
		t.Error("took a VPN that is off")
	}
	set(true)
	defer vpn.Set(exe, id, false)
	if got := ask(); got != "" {
		t.Errorf("at first: %q", got)
	}
	n, err := home.Look()
	if err != nil || n.Gateway != "192.168.77.10" || n.IP != "192.168.77.251" {
		t.Errorf("%+v, %v", n, err)
	}
	if err := home.Set(exe, id, ""); err != nil {
		t.Fatal(err)
	}
	defer home.Set(exe, "", "")
	sh("sudo ip route add " + real + " && sudo ip route del default via 192.168.77.1 dev br-home metric 1 && sudo ip route add default via 192.168.77.1 dev br-home metric 9000")
	state("shared", home.Works)
	is("shared", "nm-home")
	time.Sleep(3 * time.Second)
	if s := home.Get(); len(s.Devices) != 1 || s.Devices[0] != (home.Device{IP: "192.168.77.50", Works: true}) {
		t.Errorf("%+v", s)
	}
	set(false)
	is("the VPN is off", "")
	state("the VPN is off", home.Down)
	is("the VPN is off", "")
	sh("sudo systemctl kill -s KILL network-mesh-home")
	set(true)
	is("the VPN and the service are back", "nm-home")
	sh("sudo systemctl stop network-mesh-home")
	if s := home.Get(); s.Status != home.Stopped {
		t.Errorf("%+v", s)
	}
	set(false)
	is("without the service", "")
	sh("sudo systemctl start network-mesh-home")
	sh("sudo " + exe + " helper reapply")
	set(true)
	is("after an update", "nm-home")
	if err := home.Set(exe, "", ""); err != nil {
		t.Fatal(err)
	}
	is("turned off", "")
	if got := shell("cat /proc/sys/net/ipv4/ip_forward /proc/sys/net/ipv4/conf/br-home/forwarding | sort -u"); got != "0" {
		t.Errorf("forwarding after turning off: %s", got)
	}
	if out := shell("sudo nft list tables | grep mesh_home; ip rule | grep 'iif br-home'; ls /etc/network-mesh/home* /etc/systemd/system/network-mesh-home.service /run/network-mesh-home 2> /dev/null; sudo iptables -S FORWARD 2> /dev/null | grep mesh_home; true"); out != "" {
		t.Error(out)
	}
	if home.Get().On {
		t.Error("still on")
	}
}
