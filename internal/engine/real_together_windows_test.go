package engine

import (
	"context"
	"fmt"
	"net"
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

// TestRealTogether has two servers give this computer the same address, the same
// port and the whole internet.
func TestRealTogether(t *testing.T) {
	exe := realExe(t)
	helper := func(args ...string) string {
		out, err := exec.Command(exe, append([]string{"helper", "vpn"}, args...)...).CombinedOutput()
		s := strings.TrimSpace(string(out))
		if err != nil {
			s += " " + err.Error()
		}
		return s
	}
	must := func(args ...string) {
		t.Helper()
		start := time.Now()
		s := helper(args...)
		if t.Logf("%v: %q in %v", args, s, time.Since(start).Round(time.Millisecond)); s != "" {
			t.Fatal(args, s)
		}
	}
	// The servers are on the computer's own address, not on 127.0.0.1: the way
	// there is one that a VPN can take away.
	c, err := net.Dial("udp4", "1.1.1.1:53")
	if err != nil {
		t.Fatal(err)
	}
	here := c.LocalAddr().(*net.UDPAddr).IP.String()
	c.Close()
	servers, confs := map[string]*device.Device{}, map[string]string{}
	names := []string{"nm-a", "nm-b"}
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(shell(`$b = [IO.File]::Open('C:\\Program Files\\Network_Mesh\\WireGuard\\log.bin','Open','Read','ReadWrite'); $r = New-Object IO.StreamReader $b; ($r.ReadToEnd() -replace '[^\x20-\x7e]+', "` + "`n" + `") -split "` + "`n" + `" | Where-Object { $_.Length -gt 12 } | Select-Object -Last 60`))
			t.Log(shell("Get-NetIPAddress | Format-Table InterfaceAlias,IPAddress,PrefixLength,AddressState | Out-String -Width 200; route print -4; Get-Service *Mesh* | Format-Table | Out-String; Get-WinEvent -LogName System -MaxEvents 15 | Format-List TimeCreated,ProviderName,Message | Out-String"))
		}
		for _, n := range names {
			t.Logf("remove %s: %s", n, helper("remove", "wg:"+n))
		}
	})
	for _, name := range names {
		mine, theirs := key.NewNode(), key.NewNode()
		tun, stack, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr("10.8.0.1"), netip.MustParseAddr("1.1.1.1")}, nil, 1420)
		if err != nil {
			t.Fatal(err)
		}
		port := freeUDPPort(t)
		dev := device.NewDevice(tun, wgconn.NewDefaultBind(), device.NewLogger(device.LogLevelError, name+" peer: "))
		t.Cleanup(dev.Close)
		if err := dev.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=%d\npublic_key=%s\nallowed_ip=10.8.0.2/32\n", hexKey(theirs.Raw32()), port, hexKey(mine.Public().Raw32()))); err != nil {
			t.Fatal(err)
		}
		if err := dev.Up(); err != nil {
			t.Fatal(err)
		}
		servers[name] = dev
		for _, at := range []string{"10.8.0.1:80", "1.1.1.1:80"} {
			ln, err := stack.ListenTCPAddrPort(netip.MustParseAddrPort(at))
			if err != nil {
				t.Fatal(err)
			}
			go func() {
				for {
					c, err := ln.Accept()
					if err != nil {
						return
					}
					go greet(c, name+" sees "+c.RemoteAddr().(*net.TCPAddr).IP.String())
				}
			}()
		}
		file := filepath.Join(t.TempDir(), name+".conf")
		conf := fmt.Sprintf("[Interface]\nPrivateKey = %s\nListenPort = 51820\nAddress = 10.8.0.2/24\n[Peer]\nPublicKey = %s\nAllowedIPs = 0.0.0.0/0\nEndpoint = %s:%d\nPersistentKeepalive = 5\n",
			b64(mine.Raw32()), b64(theirs.Public().Raw32()), here, port)
		confs[name] = conf
		if err := os.WriteFile(file, []byte(conf), 0o600); err != nil {
			t.Fatal(err)
		}
		must("add", file)
	}
	// The app gives a VPN for programs such a route; see netsetup.missingWays.
	way := func(name string) {
		if out := shell("New-NetRoute -InterfaceAlias " + name + " -DestinationPrefix 0.0.0.0/0 -RouteMetric 9000 -PolicyStore ActiveStore -ErrorAction Stop | Out-Null"); strings.TrimSpace(out) != "" {
			t.Error(out)
		}
	}
	through := func(name, addr string) func() (string, error) {
		return func() (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return ask(dialThrough(ctx, name, "tcp", netip.MustParseAddrPort(addr)))
		}
	}
	began := time.Now()
	expect := func(what, who string, f func() (string, error)) {
		t.Helper()
		if time.Since(began) > 6*time.Minute {
			t.Fatal("too much has failed, and the machine has to get its internet back: ", what)
		}
		var got string
		var err error
		for range 5 {
			if got, err = f(); err == nil && strings.HasPrefix(got, who+" sees 10.8.0.2") {
				t.Logf("%s: %s", what, got)
				return
			}
			time.Sleep(time.Second)
		}
		t.Errorf("%s: %q, %v, want %s", what, got, err, who)
	}
	both := func(what, whole string) {
		t.Helper()
		for _, addr := range []string{"10.8.0.1:80", "1.1.1.1:80"} {
			expect(what+", usual way to "+addr, whole, osDial("tcp", addr))
			for _, n := range names {
				expect(what+", through "+n+" to "+addr, n, through(n, addr))
			}
		}
	}

	must("up", "wg:nm-a")
	expect("one alone", "nm-a", osDial("tcp", "1.1.1.1:80"))
	if s := helper("up", "wg:nm-b"); !strings.Contains(s, "has the whole internet: nm-a") {
		t.Fatalf("a second one for the whole internet: %q", s)
	}
	expect("after the refusal", "nm-a", osDial("tcp", "1.1.1.1:80"))

	must("only", "wg:nm-b")
	must("up", "wg:nm-b")
	way("nm-b")
	both("b for programs", "nm-a")

	// "No internet without a VPN" knows the one in the cell by its adapter.
	t.Log(strings.TrimSpace(shell("(Get-NetAdapter -Name nm-*).InterfaceDescription -join ', '")))
	lock := func(ids ...string) {
		t.Helper()
		args := []string{"helper", "lock", "set"}
		for _, id := range ids {
			args = append(args, id, "")
		}
		if out, err := exec.Command(exe, args...).CombinedOutput(); err != nil {
			t.Errorf("lock %v: %v %s", ids, err, out)
		}
	}
	t.Cleanup(func() {
		if _, err := os.Stat(exe); err == nil {
			lock()
		}
	}) // or the machine stays without internet
	lock("wg:nm-a", "wg:nm-b")
	both("with the lock", "nm-a")
	shell("Get-CimInstance Win32_Service -Filter \"Name='NetworkMeshWireGuard`$nm-b'\" | ForEach-Object { Stop-Process -Force -Id $_.ProcessId }")
	if got, err := through("nm-b", "1.1.1.1:80")(); err == nil {
		t.Errorf("the cell is dead: %q", got)
	}
	expect("the cell is dead, the other one", "nm-a", osDial("tcp", "1.1.1.1:80"))
	shell("Start-Service 'NetworkMeshWireGuard$nm-b'; Start-Sleep 2")
	way("nm-b")
	expect("the cell again", "nm-b", through("nm-b", "1.1.1.1:80"))
	lock("wg:nm-a")
	time.Sleep(3 * time.Second)
	if got, err := through("nm-b", "1.1.1.1:80")(); err == nil {
		t.Errorf("a VPN that the lock does not know: %q", got)
	}
	expect("the one that it knows", "nm-a", osDial("tcp", "1.1.1.1:80"))
	lock()

	// The one with the whole internet cannot close the other ways itself now.
	if out := shell("(Get-NetRoute -InterfaceAlias nm-a -AddressFamily IPv4).DestinationPrefix"); !strings.Contains(out, "128.0.0.0/1") {
		t.Errorf("a is not open: %s", out)
	}
	// Not with PowerShell: it fails while adapters come and go.
	usual := adapterNames(t)[here]
	past := func(addr string) error {
		_, err := through(usual, addr)()
		return err
	}
	for _, addr := range []string{"8.8.8.8:53", "[2001:4860:4860::8888]:443"} {
		if err := past(addr); err == nil || !strings.Contains(err.Error(), "forbidden") && !strings.HasPrefix(addr, "[") {
			t.Errorf("past the VPN to %s through %q: %v", addr, usual, err)
		}
	}

	servers["nm-a"].Down()
	expect("a is dead", "nm-b", through("nm-b", "1.1.1.1:80"))
	if got, err := osDial("tcp", "1.1.1.1:80")(); err == nil {
		t.Errorf("the usual way without its server: %q", got)
	}
	servers["nm-a"].Up()
	expect("a is back", "nm-a", osDial("tcp", "1.1.1.1:80"))

	// The computer starts anew: both services come at once.
	if out := strings.TrimSpace(shell("Get-Service 'NetworkMeshWireGuard$nm-*' | Stop-Service; foreach ($n in 'nm-a','nm-b') { sc.exe start ('NetworkMeshWireGuard$' + $n) | Out-Null }; Start-Sleep 6; (Get-Service 'NetworkMeshWireGuard$nm-*').Status -join ','")); out != "Running,Running" {
		t.Errorf("after a start of the computer: %s", out)
	}
	way("nm-b")
	both("after a start of the computer", "nm-a")

	// The other way round, and the first one is now the one in the cell.
	must("down", "wg:nm-a")
	must("down", "wg:nm-b")
	must("up", "wg:nm-b")
	must("up", "wg:nm-a")
	way("nm-b")
	both("a after b", "nm-a")

	must("only", "wg:nm-a")
	time.Sleep(4 * time.Second)
	if err := past("8.8.8.8:53"); err != nil && strings.Contains(err.Error(), "forbidden") {
		t.Errorf("both are for programs, and the computer finds no names: %v", err)
	}
	must("whole", "wg:nm-b")
	way("nm-a")
	both("a for programs", "nm-b")

	must("down", "wg:nm-a")
	must("down", "wg:nm-b")
	if out := strings.TrimSpace(shell("(Get-NetAdapter -Name nm-* -ErrorAction SilentlyContinue).Name")); out != "" {
		t.Errorf("adapters are left: %s", out)
	}
	must("whole", "wg:nm-a")
	must("up", "wg:nm-a") // nothing is for programs now, so it closes the other ways again
	if out := shell("(Get-NetRoute -InterfaceAlias nm-a -AddressFamily IPv4).DestinationPrefix"); !strings.Contains(out, "0.0.0.0/0") {
		t.Errorf("a does not close the other ways again: %s", out)
	}

	// Its server has a name now, which Windows has to ask for on the usual way.
	must("down", "wg:nm-a")
	named := filepath.Join(t.TempDir(), "nm-c.conf")
	if err := os.WriteFile(named, []byte(strings.Replace(confs["nm-a"], here+":", strings.ReplaceAll(here, ".", "-")+".sslip.io:", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	must("add", named)
	names = append(names, "nm-c")
	must("up", "wg:nm-c")
	expect("a server with a name", "nm-a", osDial("tcp", "1.1.1.1:80"))
	must("only", "wg:nm-b")
	shell("Clear-DnsClientCache")
	must("up", "wg:nm-b")
	way("nm-b")
	beside := func(what string) {
		t.Helper()
		expect(what, "nm-a", osDial("tcp", "1.1.1.1:80"))
		expect(what+", the one for programs", "nm-b", through("nm-b", "1.1.1.1:80"))
		if err := past("8.8.8.8:53"); err == nil || !strings.Contains(err.Error(), "forbidden") {
			t.Errorf("%s: names go past the VPN: %v", what, err)
		}
	}
	beside("a server with a name, beside another VPN")
	if out := strings.TrimSpace(shell("Stop-Service 'NetworkMeshWireGuard$nm-c'; Clear-DnsClientCache; Start-Service 'NetworkMeshWireGuard$nm-c'")); out != "" {
		t.Error(out)
	}
	beside("a server with a name, after a start of the computer")

	// The program goes while both are on.
	if os.Getenv("NM_REAL_UNINSTALL") != "" {
		out := shell(`Start-Process -Wait 'C:\Program Files\Network_Mesh\uninstall.exe' '/S _?=C:\Program Files\Network_Mesh'; Start-Sleep 3; (Get-Service 'NetworkMesh*').Name; (Get-NetAdapter -Name nm-* -ErrorAction SilentlyContinue).Name`)
		if strings.TrimSpace(out) != "" {
			t.Errorf("left after the program was removed: %s", out)
		}
		c, err := net.DialTimeout("tcp", "github.com:443", 20*time.Second)
		if err != nil {
			t.Errorf("no internet after the program was removed: %v", err)
		} else {
			c.Close()
		}
	}
}

// adapterNames lists the names of the network adapters by their addresses.
func adapterNames(t *testing.T) map[string]string {
	t.Helper()
	l, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, i := range l {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				out[n.IP.String()] = i.Name
			}
		}
	}
	return out
}
