package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tailscale.com/types/key"

	"network-mesh/internal/config"
	"network-mesh/internal/home"
	"network-mesh/internal/vpn"
)

// TestRealCard takes the real network card for the network at home.
func TestRealCard(t *testing.T) {
	exe := realExe(t)
	lan, err := home.Find()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("at home: %+v", lan)
	file := filepath.Join(t.TempDir(), "nm-far.conf")
	os.WriteFile(file, []byte(fmt.Sprintf("[Interface]\nPrivateKey = %s\nAddress = 10.75.0.1/24\n\n[Peer]\nPublicKey = %s\nAllowedIPs = 0.0.0.0/1, 128.0.0.0/1\nEndpoint = 192.0.2.77:51820\nPersistentKeepalive = 5\n",
		b64(key.NewNode().Raw32()), b64(key.NewNode().Public().Raw32()))), 0o600)
	t.Log(shell("& '" + exe + "' helper vpn add '" + file + "'"))
	defer shell("& '" + exe + "' helper vpn remove wg:nm-far")
	vpn.Scan(exe)
	ask := func(when string) {
		t.Helper()
		for range 3 {
			begun := time.Now()
			t.Logf("%s: the computer itself: TCP %s, UDP %s, %v", when, asProgram("tcp", "1.1.1.1:80"), asProgram("udp", "1.1.1.1:53"), time.Since(begun))
		}
	}
	wire := func(when string) {
		t.Helper()
		if err := vpn.Set(exe, "wg:nm-far", true); err != nil {
			t.Error(err)
		}
		shell("pktmon stop; pktmon filter remove; pktmon filter add far -i 192.0.2.77; Remove-Item C:\\w.* -ErrorAction SilentlyContinue; pktmon start --capture --comp nics --pkt-size 64 --file-name C:\\w.etl")
		time.Sleep(14 * time.Second)
		shell("pktmon stop")
		vpn.Set(exe, "wg:nm-far", false)
		t.Logf("%s: packets of WireGuard on the real card: %s", when, shell("pktmon etl2txt C:\\w.etl --out C:\\w.txt | Out-Null; $l = Select-String -Path C:\\w.txt -Pattern 'ethertype.*192\\.0\\.2\\.77'; @($l).Count; $l | Select-Object -First 2 | ForEach-Object { $_.Line }"))
	}
	ask("before")
	wire("before")
	l := realLab(t)
	a := newApp(t, l)
	defer a.kill()
	share := config.Home{VPN: "wg:nm-far", Net: "if:nm-far", Iface: lan.Iface, Prefix: lan.Prefix.String(), Router: lan.Router.String()}
	a.must("home/set", map[string]any{"home": share}, nil)
	a.run("permit")
	defer func() { a.start(); a.ready(); a.must("home/set", map[string]any{"home": nil}, nil); a.run("permit") }()
	state := func() {
		var s home.State
		err := a.call("home", nil, &s)
		t.Logf("status %s %s, %v", s.Status, s.Error, err)
	}
	time.Sleep(8 * time.Second)
	state()
	ask("shared, the VPN is off")
	wire("shared")
	state()
	a.kill()
	time.Sleep(5 * time.Second)
	ask("without the app")
	time.Sleep(15 * time.Second)
	a.start()
	a.ready()
	share = config.Home{VPN: home.Direct, Iface: lan.Iface, Prefix: lan.Prefix.String(), Router: lan.Router.String()}
	a.must("home/set", map[string]any{"home": share}, nil)
	time.Sleep(8 * time.Second)
	state()
	ask("without a VPN")
	a.kill()
	time.Sleep(3 * time.Second)
	ask("at the end")
	t.Fail() // for the log
}
