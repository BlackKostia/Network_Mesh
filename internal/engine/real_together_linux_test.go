package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tailscale.com/types/key"

	"network-mesh/internal/config"
	"network-mesh/internal/vpn"
)

// twoServers makes two WireGuard servers with the same settings. Each has a
// network namespace, so that packets to them really leave through an adapter.
// Both answer at 10.8.0.1 and, as the internet does, at 192.0.2.9.
const twoServers = `set -e
mkdir -p "$DIR"; cd "$DIR"
for i in 1 2; do n=nmsrv$i
  ip netns add $n
  ip link add nmlab$i type veth peer name eth0 netns $n
  nmcli device set nmlab$i managed no >/dev/null 2>&1 || true
  ip addr add 198.51.10$i.1/24 dev nmlab$i; ip link set nmlab$i up
  ip -n $n link set lo up; ip -n $n addr add 198.51.10$i.2/24 dev eth0; ip -n $n link set eth0 up; ip -n $n route add default via 198.51.10$i.1
  ip -n $n addr add 203.0.113.$i/32 dev eth0
  ip -n $n link add wg0 type wireguard
  eval "echo \$KEY$i" > key$i
  ip netns exec $n wg set wg0 listen-port 51820 private-key key$i peer "$PEER" allowed-ips 10.8.0.2/32
  ip -n $n addr add 10.8.0.1/24 dev wg0; ip -n $n addr add 192.0.2.9/32 dev wg0; ip -n $n link set wg0 up
  ip netns exec $n iptables -A INPUT -i eth0 -d 192.0.2.9 -j DROP
  mkdir w$i; echo "server$i" > w$i/index.html
  (cd w$i && exec setsid ip netns exec $n python3 -m http.server 80) >/dev/null 2>&1 &
done
ip route show default | grep -q . || ip route add default via 198.51.102.2 metric 5000
sleep 1`

// TestRealTogether turns on two WireGuard networks that are the same but for
// their servers, with NetworkManager.
func TestRealTogether(t *testing.T) {
	if os.Getenv("NM_REAL_TOGETHER") == "" {
		t.Skip("NM_REAL_TOGETHER is not set")
	}
	dir := t.TempDir()
	mine, one, two := key.NewNode(), key.NewNode(), key.NewNode()
	setup := exec.Command("bash", "-c", twoServers)
	setup.Env = append(os.Environ(), "DIR="+filepath.Join(dir, "lab"), "KEY1="+b64(one.Raw32()), "KEY2="+b64(two.Raw32()), "PEER="+b64(mine.Public().Raw32()))
	setup.Stderr = os.Stderr
	t.Cleanup(func() {
		exec.Command("bash", "-c", "for n in nmsrv1 nmsrv2; do ip netns pids $n | xargs -r kill; ip netns del $n; done").Run()
	})
	if err := setup.Run(); err != nil {
		t.Fatal(err)
	}
	add := func(name, server string, public [32]byte, address string, port int) string {
		listen := ""
		if port > 0 {
			listen = fmt.Sprintf("ListenPort = %d\n", port)
		}
		file := filepath.Join(dir, name+".conf")
		text := fmt.Sprintf("[Interface]\nPrivateKey = %s\n%sAddress = %s\nDNS = 10.8.0.1\n[Peer]\nPublicKey = %s\nAllowedIPs = 0.0.0.0/0\nEndpoint = %s:51820\n", b64(mine.Raw32()), listen, address, b64(public), server)
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		id, err := vpn.Import(file)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	ask := func(iface, host string) string {
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		defer cancel()
		tr := &http.Transport{}
		if iface != "" {
			tr.DialContext = nil
			c, err := dialThrough(ctx, iface, "tcp", netip.MustParseAddrPort(host+":80"))
			if err != nil {
				return "nothing"
			}
			defer c.Close()
			fmt.Fprintf(c, "GET / HTTP/1.0\r\n\r\n")
			c.SetDeadline(time.Now().Add(4 * time.Second))
			b, _ := io.ReadAll(c)
			_, body, _ := strings.Cut(string(b), "\r\n\r\n")
			return strings.TrimSpace(body)
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+host+"/", nil)
		r, err := tr.RoundTrip(req)
		if err != nil {
			return "nothing"
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return strings.TrimSpace(string(b))
	}
	const inside, internet = "10.8.0.1", "192.0.2.9"
	expect := func(what, iface, host, want string) {
		t.Helper()
		got := ask(iface, host)
		for range 3 {
			if got == want {
				break
			}
			time.Sleep(time.Second)
			got = ask(iface, host)
		}
		if got != want {
			t.Errorf("%s: %q instead of %q\n%s", what, got, want, shell("ip rule; ip route show table all | grep nmsame; sudo wg show all fwmark; sudo wg show all latest-handshakes"))
		}
	}
	for _, address := range []string{"10.8.0.2/24", "10.8.0.2/32"} {
		t.Run(strings.ReplaceAll(address, "/", "-"), func(t *testing.T) {
			a := add("nmsame1", "198.51.101.2", one.Public().Raw32(), address, 51999)
			defer vpn.Remove(a)
			b := add("nmsame2", "203.0.113.2", two.Public().Raw32(), address, 51999)
			defer vpn.Remove(b)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(vpn.Set("", a, true))
			expect("the first alone", "", internet, "server1")
			var e *config.Error
			if err := vpn.Set("", b, true); !errors.As(err, &e) || e.Code != "vpn_both" || e.Detail != a {
				t.Fatalf("the second was let in: %v", err)
			}
			must(vpn.SetOnly("", b, true))
			must(vpn.Set("", b, true)) // and gets another port
			all := func(rest string) {
				t.Helper()
				expect("the rest", "", internet, rest)
				for i, dev := range []string{"nmsame1", "nmsame2"} {
					expect("a program in "+dev, dev, internet, fmt.Sprintf("server%d", i+1))
					expect("a device in "+dev, dev, inside, fmt.Sprintf("server%d", i+1))
				}
			}
			all("server1")
			// The way to the second server is not inside the first VPN.
			shell("sudo ip link set nmlab1 down")
			expect("a program while the whole VPN is dead", "nmsame2", internet, "server2")
			if got := ask("", internet); got != "nothing" {
				t.Errorf("the rest while its VPN is dead: %s", got)
			}
			shell("sudo ip link set nmlab1 up")
			must(vpn.SetOnly("", a, true))
			for i, dev := range []string{"nmsame1", "nmsame2"} {
				expect("both for programs: "+dev, dev, internet, fmt.Sprintf("server%d", i+1))
			}
			if got := ask("", internet); strings.HasPrefix(got, "server") {
				t.Errorf("the rest still goes through a VPN: %s", got)
			}
			must(vpn.SetOnly("", b, false))
			all("server2")
			// One dies: the other goes on, and its programs do not go astray.
			shell("sudo ip link set nmlab1 down")
			expect("the living one", "nmsame2", internet, "server2")
			if got := ask("nmsame1", internet); got != "nothing" {
				t.Errorf("through the dead one: %s", got)
			}
			shell("sudo ip link set nmlab1 up")
			// The server is gone for a while and comes back.
			expect("the server is back", "nmsame1", internet, "server1")
			// The computer sleeps, and later starts anew: both come at once.
			for _, id := range []string{a, b} {
				must(exec.Command("nmcli", "connection", "modify", strings.TrimPrefix(id, "nm:"), "connection.autoconnect", "yes").Run())
			}
			sleep := func(on bool) {
				if out := shell(fmt.Sprintf("busctl call org.freedesktop.NetworkManager /org/freedesktop/NetworkManager org.freedesktop.NetworkManager Sleep b %v", on)); strings.TrimSpace(out) != "" {
					t.Fatal(out)
				}
			}
			sleep(true)
			time.Sleep(2 * time.Second)
			if got := ask("nmsame2", internet); got != "nothing" {
				t.Errorf("asleep: %s", got)
			}
			sleep(false)
			t.Log("after a sleep")
			all("server2")
			if os.Getenv("NM_REAL_BOX") != "" {
				shell("pkill -x NetworkManager; sleep 2; ip link del nmsame1; ip link del nmsame2; NetworkManager --config=/tmp/nm.conf")
				t.Log("after a restart")
				all("server2")
			}
			if deb := os.Getenv("NM_REAL_DEB"); deb != "" {
				t.Log(shell("dpkg --force-depends -i " + deb + " 2>&1 | tail -3; dpkg --force-depends -r network-mesh 2>&1 | tail -3"))
				if _, err := os.Stat("/usr/bin/network-mesh"); err == nil {
					t.Error("the program is still there")
				}
				t.Log("after the program is removed")
				all("server2")
			}
			must(vpn.Set("", b, false))
			if got := ask("nmsame2", internet); got != "nothing" {
				t.Errorf("through one that is off: %s", got)
			}
		})
	}
}

// TestRealBesideWgQuick has wg-quick hold the whole internet, which this program
// cannot change. A second one must not stop everything.
func TestRealBesideWgQuick(t *testing.T) {
	if os.Getenv("NM_REAL_BOX") == "" {
		t.Skip("NM_REAL_BOX is not set")
	}
	dir := t.TempDir()
	mine, other := key.NewNode(), key.NewNode()
	conf := func(name, address string) string {
		file := filepath.Join(dir, name+".conf")
		os.WriteFile(file, []byte(fmt.Sprintf("[Interface]\nPrivateKey = %s\nAddress = %s\n[Peer]\nPublicKey = %s\nAllowedIPs = 0.0.0.0/0\nEndpoint = 203.0.113.9:51820\n", b64(mine.Raw32()), address, b64(other.Public().Raw32()))), 0o600)
		return file
	}
	first, second := conf("nmquick", "10.8.0.2/32"), conf("nmsecond", "10.8.0.2/32")
	id, err := vpn.Import(second)
	if err != nil {
		t.Fatal(err)
	}
	defer vpn.Remove(id)
	if out, err := exec.Command("wg-quick", "up", first).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	defer exec.Command("wg-quick", "down", first).Run()
	refused := func(what string, err error) {
		t.Helper()
		var e *config.Error
		if !errors.As(err, &e) || e.Code != "vpn_both_file" || e.Detail != "nmquick" {
			t.Errorf("%s: %v", what, err)
		}
	}
	refused("both whole", vpn.Set("", id, true))
	if err := vpn.SetOnly("", id, true); err != nil {
		t.Fatal(err)
	}
	refused("for programs, the same address", vpn.Set("", id, true))
	// And the other way round: a file in its folder beside a running one.
	os.MkdirAll("/etc/wireguard", 0o700)
	b, _ := os.ReadFile(second)
	os.WriteFile("/etc/wireguard/nmthird.conf", b, 0o600)
	defer os.Remove("/etc/wireguard/nmthird.conf")
	if err := vpn.Helper([]string{"up", "wg:nmthird"}, io.Discard); err == nil || !strings.Contains(err.Error(), "has the whole internet: nmquick") {
		t.Errorf("a second file: %v", err)
	}
}
