package engine

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	wgconn "golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"
	"tailscale.com/types/key"
)

// Experiment: two WireGuard networks with (partly) the same settings.
func TestLabSame(t *testing.T) {
	exe := realExe(t)
	helper := func(args ...string) string {
		out, err := exec.Command(exe, append([]string{"helper", "vpn"}, args...)...).CombinedOutput()
		s := strings.TrimSpace(string(out))
		if err != nil {
			s += " ERR " + err.Error()
		}
		reg := shell("(Get-ItemProperty HKLM:\\Software\\Network_Mesh -ErrorAction SilentlyContinue).Error")
		return s + " | " + strings.TrimSpace(reg)
	}
	mk := func(name, addr, allowed string, myPort int, more string) {
		mine, theirs := key.NewNode(), key.NewNode()
		tun, stack, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr("10.8.0.1"), netip.MustParseAddr("1.1.1.1")}, nil, 1420)
		if err != nil {
			t.Fatal(err)
		}
		port := freeUDPPort(t)
		dev := device.NewDevice(tun, wgconn.NewDefaultBind(), device.NewLogger(device.LogLevelError, name+" peer: "))
		t.Cleanup(dev.Close)
		if err := dev.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=%d\npublic_key=%s\nallowed_ip=0.0.0.0/0\n", hexKey(theirs.Raw32()), port, hexKey(mine.Public().Raw32()))); err != nil {
			t.Fatal(err)
		}
		dev.Up()
		for _, ip := range []string{"10.8.0.1:80", "1.1.1.1:80"} {
			ln, err := stack.ListenTCPAddrPort(netip.MustParseAddrPort(ip))
			if err != nil {
				t.Fatal(err)
			}
			go func() {
				for {
					c, err := ln.Accept()
					if err != nil {
						return
					}
					go greet(c, name)
				}
			}()
		}
		listen := ""
		if myPort > 0 {
			listen = fmt.Sprintf("ListenPort = %d\n", myPort)
		}
		file := filepath.Join(t.TempDir(), name+".conf")
		conf := fmt.Sprintf("[Interface]\nPrivateKey = %s\n%sAddress = %s\n%s[Peer]\nPublicKey = %s\nAllowedIPs = %s\nEndpoint = 127.0.0.1:%d\nPersistentKeepalive = 5\n",
			b64(mine.Raw32()), listen, addr, more, b64(theirs.Public().Raw32()), allowed, port)
		os.WriteFile(file, []byte(conf), 0o600)
		t.Logf("add %s: %s", name, helper("add", file))
	}
	try := func(iface, dst string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c, err := dialThrough(ctx, iface, "tcp", netip.MustParseAddrPort(dst))
		if err != nil {
			return err.Error()
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		b := make([]byte, 100)
		n, err := c.Read(b)
		return fmt.Sprintf("%q from %v %v", b[:n], c.LocalAddr(), err)
	}
	plain := func(dst string) string {
		s, err := osDial("tcp", dst)()
		return fmt.Sprintf("%q %v", s, err)
	}
	pair := func(what string, a, b [2]string, pa, pb int, more string, web bool) {
		t.Logf("=== %s", what)
		mk("nm-a", a[0], a[1], pa, more)
		mk("nm-b", b[0], b[1], pb, more)
		start := time.Now()
		t.Logf("up a: %s (%v)", helper("up", "wg:nm-a"), time.Since(start))
		start = time.Now()
		t.Logf("up b: %s (%v)", helper("up", "wg:nm-b"), time.Since(start))
		time.Sleep(3 * time.Second)
		t.Log(shell("Get-NetIPAddress -AddressFamily IPv4 | Where-Object InterfaceAlias -like 'nm-*' | Format-Table InterfaceAlias,IPAddress,PrefixLength,AddressState | Out-String"))
		t.Log(shell("Get-NetRoute -AddressFamily IPv4 | Where-Object InterfaceAlias -like 'nm-*' | Format-Table InterfaceAlias,DestinationPrefix,RouteMetric | Out-String"))
		for _, dst := range []string{"10.8.0.1:80", "1.1.1.1:80"} {
			if dst == "1.1.1.1:80" && !web {
				continue
			}
			t.Logf("%s plain: %s", dst, plain(dst))
			t.Logf("%s via a: %s", dst, try("nm-a", dst))
			t.Logf("%s via b: %s", dst, try("nm-b", dst))
		}
		for _, n := range []string{"nm-a", "nm-b"} {
			t.Logf("down %s: %s", n, helper("down", "wg:"+n))
			t.Logf("remove %s: %s", n, helper("remove", "wg:"+n))
		}
	}
	const n = "10.8.0.0/24"
	pair("same range, own addresses differ", [2]string{"10.8.0.2/24", n}, [2]string{"10.8.0.3/24", n}, 0, 0, "", false)
	pair("same range, same own address", [2]string{"10.8.0.2/24", n}, [2]string{"10.8.0.2/24", n}, 0, 0, "", false)
	pair("same ListenPort", [2]string{"10.8.0.2/24", n}, [2]string{"10.8.0.3/24", n}, 51820, 51820, "", false)
	pair("everything the same, Table = off", [2]string{"10.8.0.2/32", "0.0.0.0/0"}, [2]string{"10.8.0.2/32", "0.0.0.0/0"}, 0, 0, "Table = off\n", true)
}
