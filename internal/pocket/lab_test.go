//go:build zerotier && cgo

package pocket

import (
	"bufio"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tailscale.com/net/netns"
	"tailscale.com/tstest/integration"
	"tailscale.com/types/logger"
)

// TestLab is not a test by itself. It runs servers of all kinds for the check on
// a real Android, see android/check/check.sh: LAB is a folder for what the phone
// needs to know, LAB_IP the address of this computer that the phone reaches.
// It ends when the file "done" appears there.
func TestLab(t *testing.T) {
	dir := os.Getenv("LAB")
	if dir == "" {
		t.Skip("only for the check on Android")
	}
	netns.SetEnabled(false)
	derp := integration.RunDERPAndSTUN(t, logger.Discard, labIP)
	// Only Tailscale's own server may give names in ts.net.
	work, home := newTailnet(t, derp, "work-net.example.net"), newTailnet(t, derp, "home-net.example.net")
	tailDevice(t, work, "server", "ts work")
	tailDevice(t, home, "server", "ts home")
	wgU, wgFile, _ := newWireGuard(t, "10.50.0.2", "10.50.0.0/24", "10.50.0.5, office.example")
	host(t, wgU, "10.50.0.5", "wireguard", "office.example")
	ovU, ovFile := newOpenVPN(t, []netip.Prefix{netip.MustParsePrefix("10.50.0.0/24"), netip.MustParsePrefix("10.60.0.0/24")}, "plant.example")
	host(t, ovU, "10.8.0.1", "openvpn gateway", "plant.example")
	host(t, ovU, "10.50.0.5", "openvpn", "")
	host(t, ovU, "10.60.0.5", "openvpn 60", "")
	exitU, exitFile, exitDev := newWireGuard(t, "10.70.0.2", "0.0.0.0/0", "10.70.0.1")
	host(t, exitU, "10.70.0.1", "exit router", "example.com")
	host(t, exitU, "93.184.216.34", "exit site", "")
	network, ztIP, roots := newZeroTier(t, netip.MustParseAddr(labIP))

	// Whoever gets this answer has not gone through any VPN.
	outside, err := net.Listen("tcp", labIP+":0")
	if err != nil {
		t.Fatal(err)
	}
	go serve(outside, "outside")
	control, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := control.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadString('\n')
			switch line {
			case "exit off\n":
				exitDev.Down()
			case "exit on\n":
				exitDev.Up()
			}
			c.Write([]byte("ok\n"))
			c.Close()
		}
	}()
	if err := os.WriteFile(filepath.Join(dir, "planet"), roots, 0o644); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{
		"nets": []Net{
			{Name: "Робота", Kind: KindTailscale, Server: work, Subnets: true},
			{Name: "Дім", Kind: KindTailscale, Server: home, Subnets: true},
			{Name: "Офіс", Kind: KindWireGuard, Conf: wgFile},
			{Name: "Завод", Kind: KindOpenVPN, Conf: ovFile, User: "kostia", Password: "secret word"},
			{Name: "Друзі", Kind: KindZeroTier, NetworkID: network},
			{Name: "Вихід", Kind: KindWireGuard, Conf: exitFile},
		},
		"zerotier": ztIP, "outside": outside.Addr().String(), "control": control.Addr().String(),
	})
	if err := os.WriteFile(filepath.Join(dir, "lab.tmp"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	os.Rename(filepath.Join(dir, "lab.tmp"), filepath.Join(dir, "lab.json"))
	for deadline := time.Now().Add(40 * time.Minute); time.Now().Before(deadline); time.Sleep(time.Second) {
		if _, err := os.Stat(filepath.Join(dir, "done")); err == nil {
			return
		}
	}
	t.Error("nobody said that the check is done")
}
