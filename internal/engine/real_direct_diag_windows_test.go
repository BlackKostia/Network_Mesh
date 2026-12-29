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
		shell("pktmon stop; pktmon filter remove; pktmon filter add far -i 192.0.2.77; Remove-Item C:\\w.* -ErrorAction SilentlyContinue; pktmon start --capture --comp all --pkt-size 64 --file-name C:\\w.etl")
		time.Sleep(14 * time.Second)
		shell("pktmon stop")
		vpn.Set(exe, "wg:nm-far", false)
		t.Logf("%s: packets of WireGuard on the real card: %s", when, shell("pktmon etl2txt C:\\w.etl --out C:\\w.txt | Out-Null; $l = Select-String -Path C:\\w.txt -Pattern 'ethertype.*192\\.0\\.2\\.77'; @($l).Count; $l | Select-Object -First 2 | ForEach-Object { $_.Line }"))
	}
	ask("before")
	wire("before")
	a := newApp(t, realLab(t))
	defer a.kill()
	file = filepath.Join(t.TempDir(), "one.exe")
	b, _ := os.ReadFile(`C:\Windows\System32\curl.exe`)
	os.WriteFile(file, b, 0o700)
	a.must("program/save", config.Program{Name: "one.exe", Command: `"` + file + `" x`, Net: "wg:nm-far"}, nil)
	a.run("permit")
	time.Sleep(10 * time.Second)
	t.Logf("%+v", a.state().Programs)
	ask("a rule for a program, the VPN is off")
	wire("a rule for a program")
	t.Log(shell("Get-Content C:\\w.txt | Select-String -Pattern '51820' | Select-Object -First 12 | Out-String -Width 250"))
	a.kill()
	time.Sleep(3 * time.Second)
	ask("at the end")
	t.Fail() // for the log
}
