package engine

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	wgconn "github.com/tailscale/wireguard-go/conn"
	"github.com/tailscale/wireguard-go/device"
	"github.com/tailscale/wireguard-go/tun/netstack"
	"tailscale.com/types/key"

	"network-mesh/internal/config"
	"network-mesh/internal/vpn"
)

// The tests in this file drive the installed program on a real system, the way
// a user does: they change its network, services and other VPNs. So they run
// only on machines that are thrown away afterwards, see
// .github/workflows/check.yml. NM_REAL_EXE is the path of the program.

const onWindows = runtime.GOOS == "windows"

func realExe(t *testing.T) string {
	exe := os.Getenv("NM_REAL_EXE")
	if exe == "" {
		t.Skip("NM_REAL_EXE is not set")
	}
	return exe
}

// shell runs a line in PowerShell or sh and returns what it prints.
func shell(line string) string {
	c := exec.Command("sh", "-c", line)
	if onWindows {
		c = exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", line)
	}
	out, err := c.CombinedOutput()
	if err != nil {
		return strings.TrimSpace(string(out)) + " [" + err.Error() + "]"
	}
	return strings.TrimSpace(string(out))
}

// realLab is newLab for the installed program, which leaves the names of
// Tailscale to Tailscale's own server.
func realLab(t *testing.T) *lab {
	labZone = "example.net"
	return newLab(t)
}

// app is the installed program with its own data directory.
type app struct {
	t        *testing.T
	exe, dir string
	cmd      *exec.Cmd
}

func (a *app) run(args ...string) {
	a.t.Helper()
	c := exec.Command(a.exe, append([]string{"-dir", a.dir}, args...)...)
	if out, err := c.CombinedOutput(); err != nil {
		a.t.Fatalf("%q: %v: %s", args, err, out)
	}
}

func (a *app) start() {
	a.t.Helper()
	a.cmd = exec.Command(a.exe, "-dir", a.dir, "serve", "-port", "0")
	log, err := os.OpenFile(filepath.Join(a.dir, "test.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		a.t.Fatal(err)
	}
	defer log.Close()
	a.cmd.Stdout, a.cmd.Stderr = log, log
	if err := a.cmd.Start(); err != nil {
		a.t.Fatal(err)
	}
}

// kill ends the program without giving it time to tidy up.
func (a *app) kill() {
	if a.cmd != nil {
		a.cmd.Process.Kill()
		a.cmd.Wait()
		a.cmd = nil
	}
}

func (a *app) call(path string, in, out any) error {
	b, err := os.ReadFile(filepath.Join(a.dir, "serve.json"))
	if err != nil {
		return err
	}
	var r struct{ Addr, Token string }
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	method, body := "GET", []byte(nil)
	if in != nil {
		method = "POST"
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequest(method, "http://"+r.Addr+"/api/"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Network-Mesh-Token", r.Token)
	c := http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err = io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", path, b)
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

func (a *app) must(path string, in, out any) {
	a.t.Helper()
	if err := a.call(path, in, out); err != nil {
		a.t.Fatal(err)
	}
}

func (a *app) state() (s State) { a.t.Helper(); a.must("state", nil, &s); return s }

func (a *app) ready() {
	a.t.Helper()
	eventually(a.t, "the app connects", func() error {
		var s State
		if err := a.call("state", nil, &s); err != nil {
			return err
		}
		for _, p := range s.Profiles {
			if p.State != "on" || len(p.Peers) < 2 {
				return fmt.Errorf("%s is %s with %d peers: %s", p.ID, p.State, len(p.Peers), p.Error)
			}
		}
		return nil
	})
}

func (a *app) bridge(b config.Bridge) (id string) {
	a.t.Helper()
	b.Enabled = true
	var out struct{ ID string }
	a.must("bridge/save", b, &out)
	return out.ID
}

func (a *app) bridgeOn(id string) config.Bridge {
	a.t.Helper()
	var found config.Bridge
	eventually(a.t, "bridge is on", func() error {
		for _, b := range a.state().Bridges {
			if b.ID == id {
				if found = b.Bridge; b.State != "on" {
					return fmt.Errorf("%s bridge from %s is %s %s", b.Kind, b.From, b.State, b.Error)
				}
				return nil
			}
		}
		return errors.New("no such bridge")
	})
	return found
}

func newApp(t *testing.T, l *lab) *app {
	// One that a test before has left behind would hold the adapter and the rules.
	if onWindows {
		if out := shell(`Get-CimInstance Win32_Process | Where-Object { $_.Name -eq 'network-mesh.exe' -and $_.CommandLine -like '* serve -port 0*' } | ForEach-Object { "left from before: $($_.CommandLine)"; Stop-Process -Force $_.ProcessId }`); out != "" {
			t.Log(out)
		}
	}
	a := &app{t: t, exe: realExe(t), dir: filepath.Join(t.TempDir(), "дані програми")}
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	c := config.Default()
	c.Settings.ProxyPort = freePort(t)
	c.Profiles = []config.Profile{
		{ID: "w", Name: "Work", Alias: "work", Hostname: "many-w", ControlURL: l.work.url, AcceptRoutes: true, Enabled: true},
		{ID: "h", Name: "Home", Alias: "home", Hostname: "many-h", ControlURL: l.home.url, AcceptRoutes: true, Enabled: true},
	}
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.dir, "config.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	a.start()
	t.Cleanup(func() {
		a.kill()
		if t.Failed() {
			b, _ := os.ReadFile(filepath.Join(a.dir, "test.log"))
			t.Logf("log of the app:\n%s", b[max(0, len(b)-6000):])
			t.Log(shell(map[bool]string{
				true:  "ipconfig /all; route print -4; Get-DnsClientNrptRule; Get-Service *Mesh*,Tailscale*,WireGuard*; Get-WinEvent -LogName System -MaxEvents 15 | Format-List TimeCreated,ProviderName,Message",
				false: "ip addr; ip rule; ip route show table all; resolvectl status; systemctl --no-pager status tailscale-many-net; sudo iptables -S; sudo journalctl --no-pager -n 60",
			}[onWindows]))
		}
	})
	a.ready()
	return a
}

func osDial(network, addr string) func() (string, error) {
	return func() (string, error) {
		d := net.Dialer{Timeout: 5 * time.Second}
		return ask(d.Dial(network, addr))
	}
}

func TestRealAllApps(t *testing.T) {
	realExe(t)
	l := realLab(t)
	a := newApp(t, l)
	routes := map[bool]string{
		true:  "Get-NetRoute -AddressFamily IPv4 | Where-Object InterfaceAlias -ne 'tsmany0' | Sort-Object DestinationPrefix,ifIndex | ForEach-Object { \"$($_.DestinationPrefix) $($_.NextHop) $($_.InterfaceAlias)\" }",
		false: "ip route show table main | grep -v tsmany0",
	}[onWindows]
	before := shell(routes)
	outside := func(when string) {
		t.Helper()
		eventually(t, "other names "+when, func() error {
			_, err := net.LookupHost("github.com")
			return err
		})
		if now := shell(routes); now != before {
			t.Errorf("other routes changed %s:\n%s\nbefore:\n%s", when, now, before)
		}
	}

	a.must("allapps", map[string]bool{"Enabled": true}, nil)
	if s := a.state(); s.AllApps.State != "permit" {
		t.Fatalf("before the administrator agreed: %+v", s.AllApps)
	}
	start := time.Now()
	a.run("permit")
	t.Logf("permit took %v", time.Since(start))
	// GitHub's machines differ: on some, /etc/resolv.conf does not belong to
	// systemd-resolved, so that names without a dot cannot work.
	short := ""
	if !onWindows && shell("resolvectl status | grep -q 'mode: foreign' && ! grep -q '^hosts:.*resolve' /etc/nsswitch.conf && echo yes; true") == "yes" {
		short = ".tsm"
	}
	works := func(when string) {
		t.Helper()
		expect(t, "names "+when, "on ok ", func() (string, error) {
			var s State
			err := a.call("state", nil, &s)
			return s.AllApps.State + " " + s.AllApps.Names + " " + s.AllApps.Error, err
		})
		eventually(t, "the app knows whether short names work "+when, func() error {
			if s := a.state().AllApps; s.NoShort != (short != "") {
				return fmt.Errorf("%+v", s)
			}
			return nil
		})
		expect(t, "full name "+when, "home-nas hi", osDial("tcp", "nas.home-net.example.net:80"))
		expect(t, "name with the network "+when, "home-nas-81 hi", osDial("tcp", "nas.home.tsm:81"))
		expect(t, "short name "+when, "work-server hi", osDial("tcp", "server"+short+":80"))
		expect(t, "behind a router "+when, "lan-10.77.0.8:22 hi", osDial("tcp", "10.77.0.8.home.tsm:22"))
		expect(t, "udp "+when, "udp hi", osDial("udp", "nas.home-net.example.net:53"))
		outside(when)
	}
	works("at first")
	ping := "ping -c1 -W5 nas" + short
	if onWindows {
		ping = "ping -4 -n 2 nas; if (!$?) { exit 1 }"
	}
	if out := shell(ping); strings.Contains(out, "[exit") {
		t.Errorf("ping: %s", out)
	}

	// Bridges from the networks of this computer.
	dev := a.bridge(config.Bridge{Name: "device", Kind: "device", From: config.SystemAny, To: "h", TargetHost: "nas"})
	net1 := a.bridge(config.Bridge{Name: "subnet", Kind: "subnet", From: config.SystemAny, To: "h", Subnets: []string{homeLAN}})
	a.run("permit")
	nas := a.bridgeOn(dev).VirtualIP
	a.bridgeOn(net1)
	expect(t, "whole device", "home-nas hi", osDial("tcp", nas+":80"))
	expect(t, "whole device, udp", "udp hi", osDial("udp", nas+":53"))
	expect(t, "subnet", "lan-10.77.0.9:443 hi", osDial("tcp", "10.77.0.9:443"))
	works("with bridges")

	ln, err := l.homePC.Listen("tcp", ":7000")
	if err != nil {
		t.Fatal(err)
	}
	const size = 64 << 20
	go func() {
		if c, err := ln.Accept(); err == nil {
			c.Write(bytes.Repeat([]byte("0123456789abcdef"), size/16))
			c.Close()
		}
	}()
	c, err := net.Dial("tcp", "nas.home.tsm:7000")
	if err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	c.SetDeadline(start.Add(3 * time.Minute)) // it takes seconds
	n, err := io.Copy(io.Discard, c)
	c.Close()
	if n != size {
		t.Fatalf("got %d bytes in %v: %v", n, time.Since(start), err)
	}
	t.Logf("%.0f MiB/s through the adapter", float64(n)/(1<<20)/time.Since(start).Seconds())

	// The app dies: nothing of the system may break.
	a.kill()
	eventually(t, "the routes go away", func() error {
		if s, err := osDial("tcp", "10.77.0.9:443")(); err == nil {
			return errors.New("still answers: " + s)
		}
		return nil
	})
	outside("after the app died")
	a.start()
	a.ready()
	works("after a restart")
	a.kill()

	// The same as a service of the system.
	a.run("service", "install")
	a.ready()
	works("as a service")
	a.run("service", "remove")
	if err := a.call("state", nil, nil); err == nil {
		t.Error("the service still answers")
	}
	a.start()
	a.ready()
	works("after the service")

	for _, id := range []string{dev, net1} {
		a.must("bridge/remove", map[string]string{"id": id}, nil)
	}
	a.must("allapps", map[string]bool{"Remove": true}, nil)
	a.run("permit")
	left := map[bool]string{
		true:  "Get-NetAdapter -Name tsmany0 -ErrorAction SilentlyContinue; Get-Service NetworkMeshNet -ErrorAction SilentlyContinue; Get-DnsClientNrptRule; exit 0",
		false: "ip link show tsmany0 2>/dev/null; ip rule | grep 5200; true",
	}[onWindows]
	if out := shell(left); out != "" {
		t.Errorf("left behind: %s", out)
	}
	outside("at the end")
}

// TestRealNames is about computers where something keeps Windows from asking
// the app about names.
func TestRealNames(t *testing.T) {
	realExe(t)
	if !onWindows {
		t.Skip("only Windows needs help with this")
	}
	const (
		policy = `'HKLM:\SOFTWARE\Policies\Microsoft\Windows NT\DNSClient\DnsPolicyConfig'`
		hosts  = `C:\Windows\System32\drivers\etc\hosts`
	)
	t.Log(shell("Get-MpComputerStatus | Format-List AntivirusEnabled,RealTimeProtectionEnabled,AMRunningMode"))
	before, err := os.ReadFile(hosts)
	if err != nil {
		t.Fatal(err)
	}
	clean := func(when string) {
		t.Helper()
		eventually(t, "the hosts file is as before "+when, func() error {
			if b, err := os.ReadFile(hosts); err != nil || !bytes.Equal(b, before) {
				return fmt.Errorf("%q %v", b, err)
			}
			return nil
		})
	}
	l := realLab(t)
	a := newApp(t, l)
	empty := func() {
		t.Log("empty policy:", shell("$null = New-Item -Force "+policy+"; gpupdate /target:computer /force; exit 0"))
	}
	empty()
	a.must("allapps", map[string]bool{"Enabled": true}, nil)
	a.run("permit")
	defer func() {
		shell("Remove-NetFirewallRule -DisplayName nm-block; exit 0")
		a.must("allapps", map[string]bool{"Remove": true}, nil)
		a.run("permit")
		clean("at the end")
	}()
	names := func(when string, byFile bool) {
		t.Helper()
		start := time.Now()
		for deadline := start.Add(2 * time.Minute); ; time.Sleep(time.Second) {
			s := a.state().AllApps
			if s.State == "on" && s.Names == "ok" && s.ByFile == byFile {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: %+v", when, s)
			}
		}
		t.Logf("%s: names are there after %v", when, time.Since(start).Round(time.Second))
		expect(t, "full name "+when, "home-nas hi", osDial("tcp", "nas.home-net.example.net:80"))
		expect(t, "name with the network "+when, "home-nas-81 hi", osDial("tcp", "nas.home.tsm:81"))
		short := "server"
		if byFile { // Windows does not complete names from the file
			short += ".tsm"
		}
		expect(t, "short name "+when, "work-server hi", osDial("tcp", short+":80"))
		eventually(t, "other names "+when, func() error { _, err := net.LookupHost("github.com"); return err })
	}
	names("with an empty policy from before", false)
	if out := shell("Test-Path " + policy); out != "False" {
		t.Errorf("the empty policy is still there: %s", out)
	}
	empty()
	_, err = net.LookupHost("nas.home.tsm")
	t.Logf("with an empty policy the system says: %v", err)
	start := time.Now()
	for good := 0; good < 10; time.Sleep(time.Second) { // it may take effect late
		if _, err := net.LookupHost("nas.home.tsm"); err == nil {
			good++
		} else if good = 0; time.Since(start) > 2*time.Minute {
			t.Fatalf("the app did not notice: %v", err)
		}
	}
	t.Logf("fine after %v", time.Since(start).Round(time.Second))
	clean("while the system asks")

	// A firewall or a VPN that lets no questions through to others.
	block := func() {
		shell("New-NetFirewallRule -DisplayName nm-block -Direction Outbound -Action Block -Protocol UDP -RemotePort 53 -RemoteAddress 10.213.77.0/24,172.31.213.0/24,192.168.213.0/24,10.99.213.0/24")
		shell("New-NetFirewallRule -DisplayName nm-block -Direction Outbound -Action Block -Protocol TCP -RemotePort 53 -RemoteAddress 10.213.77.0/24,172.31.213.0/24,192.168.213.0/24,10.99.213.0/24; ipconfig /flushdns")
	}
	block()
	names("with questions blocked", true)
	b, _ := os.ReadFile(hosts)
	if !bytes.HasPrefix(b, before) || !bytes.Contains(b, []byte(" nas.home.tsm\r\n")) {
		t.Errorf("hosts: %q", b)
	}
	t.Logf("hosts has %d bytes more", len(b)-len(before))
	a.kill()
	clean("after the app died")
	a.start()
	a.ready()
	names("after a restart, still blocked", true)
	shell("Remove-NetFirewallRule -DisplayName nm-block; ipconfig /flushdns")
	names("when nothing blocks any more", false)
	clean("when nothing blocks any more")
}

// TestRealNamesOfficial is about a computer where Tailscale's own program
// runs too and has rules for names of its own.
func TestRealNamesOfficial(t *testing.T) {
	realExe(t)
	if !onWindows {
		t.Skip("only Windows has rules for names")
	}
	l := realLab(t)
	const cli = `C:\Program Files\Tailscale\tailscale.exe`
	eventually(t, "tailscale up", func() error {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, cli, "up", "--login-server="+l.home.url, "--unattended").CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s: %w", out, err)
		}
		return nil
	})
	// What it has for a tailnet: the same domain as one of ours.
	const conflict = "Add-DnsClientNrptRule -Namespace '.ts.net','.100.100.in-addr.arpa' -NameServers 100.100.100.100,fd7a:115c:a1e0::53 -Comment nm-test"
	const noConflict = "Get-DnsClientNrptRule | Where-Object Comment -eq nm-test | Remove-DnsClientNrptRule -Force"
	shell(conflict)
	defer shell(noConflict)
	const theirs = "Get-DnsClientNrptRule | Where-Object { $_.NameServers -contains '100.100.100.100' } | ForEach-Object { \"$($_.Name) $($_.Namespace -join ' ') $($_.NameServers -join ' ')\" } | Sort-Object"
	before := shell(theirs)
	t.Logf("rules of the others:\n%s", before)
	official := func(when string) {
		t.Helper()
		expect(t, "through the official client "+when, "home-nas hi", func() (string, error) {
			out, err := exec.Command(cli, "ip", "-4", "nas").Output()
			if err != nil {
				return "", err
			}
			return osDial("tcp", strings.TrimSpace(string(out))+":80")()
		})
		if now := shell(theirs); now != before {
			t.Errorf("its rules changed %s:\n%s", when, now)
		}
	}
	official("alone")
	a := newApp(t, l)
	a.must("allapps", map[string]bool{"Enabled": true}, nil)
	a.run("permit")
	start := time.Now()
	for {
		s := a.state().AllApps
		if s.State == "on" && s.Names == "ok" && !s.ByFile {
			t.Logf("names are there after %v: %+v", time.Since(start).Round(time.Second), s)
			break
		}
		if time.Since(start) > 2*time.Minute {
			t.Log(shell("Get-DnsClientNrptRule | Format-List Name,Namespace,NameServers; Get-DnsClientNrptPolicy | Format-List Namespace,NameServers; Resolve-DnsName check-1.tsm; Resolve-DnsName check-1.tsm -Server 10.213.77.254"))
			t.Fatalf("%+v", s)
		}
		time.Sleep(time.Second)
	}
	inEffect := func(when, server string) {
		t.Helper()
		eventually(t, "the rules in effect "+when, func() error {
			out := shell("Get-DnsClientNrptPolicy | Where-Object Namespace -notlike '*.arpa' | ForEach-Object { \"$($_.Namespace) $($_.NameServers -join ' ')\" }")
			if !strings.Contains(out, ".ts.net "+server) || !strings.Contains(out, ".tsm 10.213.77.254") || !strings.Contains(out, ".home-net.example.net 100.100.100.100") {
				return errors.New(out)
			}
			return nil
		})
	}
	inEffect("when the others were first", "100.100.100.100")
	expect(t, "a name of a network that only the app has", "work-server hi", osDial("tcp", "server.work.tsm:80"))
	expect(t, "a name of the network that both have", "home-nas-81 hi", osDial("tcp", "nas.home.tsm:81"))
	official("next to the app")
	shell(noConflict)
	inEffect("without the others", "10.213.77.254")
	shell(conflict)
	inEffect("when the others came later", "100.100.100.100")
	expect(t, "a name of a network that only the app has, later", "work-server hi", osDial("tcp", "server.work.tsm:80"))
	before = shell(theirs) // the rule has a new ID
	a.must("allapps", map[string]bool{"Remove": true}, nil)
	a.run("permit")
	official("after the app")
}

// TestRealInterruptions is about what happens to a computer all the time: it
// sleeps, its network goes away and comes back, and a part of the program dies.
func TestRealInterruptions(t *testing.T) {
	realExe(t)
	l := realLab(t)
	a := newApp(t, l)
	a.must("allapps", map[string]bool{"Enabled": true}, nil)
	a.run("permit")
	defer func() {
		a.must("allapps", map[string]bool{"Remove": true}, nil)
		a.run("permit")
	}()
	dev := a.bridge(config.Bridge{Name: "device", Kind: "device", From: config.SystemAny, To: "h", TargetHost: "nas"})
	a.run("permit")
	nas := a.bridgeOn(dev).VirtualIP
	works := func(when string) {
		t.Helper()
		start := time.Now()
		expect(t, "a name "+when, "home-nas hi", osDial("tcp", "nas.home.tsm:80"))
		expect(t, "the other network "+when, "work-server hi", osDial("tcp", "server.work.tsm:80"))
		expect(t, "a bridge "+when, "home-nas hi", osDial("tcp", nas+":80"))
		eventually(t, "other names "+when, func() error { _, err := net.LookupHost("github.com"); return err })
		t.Logf("%s: works after %v", when, time.Since(start).Round(100*time.Millisecond))
	}
	works("at first")

	pids := []int{a.cmd.Process.Pid}
	service := func() (pid int) {
		fmt.Sscan(shell("(Get-CimInstance Win32_Service -Filter \"Name='NetworkMeshNet'\").ProcessId"), &pid)
		return pid
	}
	if onWindows {
		pids = append(pids, service())
	}
	for _, pid := range pids {
		if err := freeze(pid, true); err != nil {
			t.Fatal(pid, err)
		}
	}
	time.Sleep(200 * time.Second) // WireGuard forgets its keys after 180
	for _, pid := range pids {
		if err := freeze(pid, false); err != nil {
			t.Fatal(pid, err)
		}
	}
	works("after a sleep")
	if !onWindows {
		return // the machine needs its network, and systemd its unit
	}

	// As a cable that is pulled out for a while.
	t.Log(shell("$n = Get-NetAdapter -Physical | Where-Object Status -eq Up; $n | Disable-NetAdapter -Confirm:$false; Start-Sleep 40; $n | Enable-NetAdapter -Confirm:$false; $n | Format-Table Name,InterfaceDescription"))
	works("after the network was gone")

	if err := exec.Command("taskkill", "/F", "/PID", fmt.Sprint(service())).Run(); err != nil {
		t.Fatal(err)
	}
	works("after the service of the adapter died")
}

// farDial connects from the other device of a VPN.
type farDial func(ctx context.Context, addr netip.AddrPort) (net.Conn, error)

func hexKey(b [32]byte) string { return hex.EncodeToString(b[:]) }
func b64(b [32]byte) string    { return base64.StdEncoding.EncodeToString(b[:]) }

// freeUDPPort asks for UDP itself: Windows reserves other ports for it than for
// TCP.
func freeUDPPort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenPacket("udp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

// wireguard gives the system's own WireGuard a configuration: this computer is
// <network>.1 and the peer, which lives in this process, is <network>.2. To the
// system the peer is a computer far away.
func wireguard(t *testing.T, name, network string) *netstack.Net {
	t.Helper()
	stack, file := farWireGuard(t, name, network)
	line := "sudo install -m 600 " + file + " /etc/wireguard/"
	if onWindows {
		dir := `C:\Program Files\WireGuard\Data\Configurations`
		line = fmt.Sprintf("New-Item -Force -ItemType Directory '%s' | Out-Null; Copy-Item '%s' '%s'", dir, file, dir)
	}
	if out := shell(line); out != "" {
		t.Fatal(out)
	}
	return stack
}

// farWireGuard makes the peer, and the file for this computer.
func farWireGuard(t *testing.T, name, network string) (stack *netstack.Net, file string) {
	t.Helper()
	mine, theirs := key.NewNode(), key.NewNode()
	tun, stack, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr(network + ".2")}, nil, 1420)
	if err != nil {
		t.Fatal(err)
	}
	myPort, port := freeUDPPort(t), freeUDPPort(t)
	dev := device.NewDevice(tun, wgconn.NewDefaultBind(), device.NewLogger(device.LogLevelError, name+" peer: "))
	t.Cleanup(dev.Close)
	if err := dev.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=%d\npublic_key=%s\nallowed_ip=0.0.0.0/0\nendpoint=127.0.0.1:%d\n",
		hexKey(theirs.Raw32()), port, hexKey(mine.Public().Raw32()), myPort)); err != nil {
		t.Fatal(err)
	}
	if err := dev.Up(); err != nil {
		t.Fatal(err)
	}
	ln, err := stack.ListenTCPAddrPort(netip.MustParseAddrPort(network + ".2:80"))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go greet(c, "wireguard")
		}
	}()
	conf := fmt.Sprintf("[Interface]\nPrivateKey = %s\nListenPort = %d\nAddress = %s.1/24\n\n[Peer]\nPublicKey = %s\nAllowedIPs = %s.0/24\nEndpoint = 127.0.0.1:%d\nPersistentKeepalive = 5\n",
		b64(mine.Raw32()), myPort, network, b64(theirs.Public().Raw32()), network, port)
	file = filepath.Join(t.TempDir(), name+".conf")
	if err := os.WriteFile(file, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	return stack, file
}

// TestRealWireGuard uses the system's own WireGuard, with a real tunnel.
func TestRealWireGuard(t *testing.T) {
	exe := realExe(t)
	const name = "nm-test"
	stack := wireguard(t, name, "10.66.0")
	known, err := vpn.Scan(exe)
	if err != nil {
		t.Fatal(err)
	}
	const id = "wg:" + name
	find := func() (vpn.VPN, bool) {
		l := vpn.Find(known).VPNs
		i := slices.IndexFunc(l, func(v vpn.VPN) bool { return v.ID == id })
		if i < 0 {
			t.Fatalf("not found in %+v", l)
		}
		return l[i], l[i].On
	}
	if _, on := find(); on {
		t.Error("on before it was turned on")
	}
	if err := vpn.Set(exe, id, true); err != nil {
		t.Fatal(err)
	}
	off := func() {
		if err := vpn.Set(exe, id, false); err != nil {
			t.Error(err)
		}
	}
	turned := false
	defer func() {
		if !turned {
			off()
		}
	}()
	expect(t, "the tunnel", "wireguard hi", osDial("tcp", "10.66.0.2:80"))
	if v, on := find(); !on || !slices.Equal(v.Devs, []string{name}) {
		t.Errorf("running: %+v", v)
	}
	peer := func(ctx context.Context, addr netip.AddrPort) (net.Conn, error) {
		return stack.DialContextTCPAddrPort(ctx, addr)
	}
	acrossBridges(t, peer, "if:"+name, "10.66.0.1", "10.66.0.2", "wireguard")
	off()
	turned = true
	eventually(t, "off", func() error {
		if v, on := find(); on {
			return fmt.Errorf("%+v", v)
		}
		return nil
	})
}

// TestRealWireGuardService has a tunnel that somebody has made a service of, with
// its file in any folder. The window of WireGuard does not show such a one.
func TestRealWireGuardService(t *testing.T) {
	if !onWindows {
		t.Skip("only Windows has these")
	}
	exe := realExe(t)
	vpn.Program = func() (string, error) { return exe, nil }
	const name, id = "nm-service", "wg:nm-service"
	_, file := farWireGuard(t, name, "10.67.0")
	service := func(what, arg string) {
		if out, err := exec.Command(`C:\Program Files\WireGuard\wireguard.exe`, what, arg).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", what, err, out)
		}
	}
	find := func() (v vpn.VPN, there bool) {
		l := vpn.Find(nil).VPNs // without a search
		i := slices.IndexFunc(l, func(v vpn.VPN) bool { return v.ID == id })
		if i < 0 {
			return v, false
		}
		return l[i], true
	}
	service("/installtunnelservice", file)
	gone := false
	defer func() {
		if !gone {
			service("/uninstalltunnelservice", name)
		}
	}()
	expect(t, "the tunnel", "wireguard hi", osDial("tcp", "10.67.0.2:80"))
	if v, there := find(); !there || !v.On || v.Edit || !v.Remove || v.Auto != "yes" || !slices.Equal(v.Devs, []string{name}) {
		t.Errorf("running: %+v %v", v, there)
	}
	// Any program can change this file, so the protection must not follow it.
	if w, err := vpn.WayOf(id); err != nil || !w.ByUser || len(w.Servers) != 1 {
		t.Errorf("its way: %+v %v", w, err)
	}
	// Another one with this name in the program's folder changes nothing.
	wireguard(t, name, "10.67.1")
	if _, err := vpn.Scan(exe); err != nil {
		t.Fatal(err)
	}
	if v, there := find(); !there || v.Edit {
		t.Errorf("beside one of the official program: %+v %v", v, there)
	}
	for _, on := range []bool{false, true} {
		if err := vpn.Set(exe, id, on); err != nil {
			t.Fatal(on, err)
		}
		if v, there := find(); !there || v.On != on {
			t.Errorf("turned to %v: %+v %v", on, v, there)
		}
	}
	expect(t, "on again", "wireguard hi", osDial("tcp", "10.67.0.2:80"))
	if err := vpn.Remove(id); err != nil {
		t.Fatal(err)
	}
	gone = true
	eventually(t, "only the one of the official program is left", func() error {
		if v, there := find(); !there || v.On || !v.Edit {
			return fmt.Errorf("%+v %v", v, there)
		}
		return nil
	})
	if _, err := os.Stat(file); err != nil {
		t.Error("its file is gone:", err)
	}

	// One of the official program is there without a search too.
	wireguard(t, name, "10.67.0")
	service("/installtunnelservice", `C:\Program Files\WireGuard\Data\Configurations\`+name+".conf")
	if v, there := find(); !there || !v.On || !v.Edit || !v.Open {
		t.Errorf("of the official program: %+v %v", v, there)
	}
	if err := vpn.Remove(id); err != nil {
		t.Fatal(err)
	}

	// The same one in this program and as a service.
	_, file = farWireGuard(t, name, "10.67.0")
	if got, err := vpn.Import(file); err != nil || got != id {
		t.Fatal(got, err)
	}
	defer vpn.Remove(id)
	if v, _ := find(); v.Twin {
		t.Errorf("alone: %+v", v)
	}
	service("/installtunnelservice", file)
	gone = false
	if err := vpn.Set(exe, id, true); err != nil {
		t.Log("beside the service:", err)
	}
	if v, _ := find(); !v.Twin {
		t.Errorf("twice: %+v", v)
	}
	if err := vpn.EndTwin(exe, id); err != nil {
		t.Fatal(err)
	}
	gone = true
	if err := vpn.Set(exe, id, true); err != nil {
		t.Fatal(err)
	}
	if v, _ := find(); v.Twin || !v.On {
		t.Errorf("alone again: %+v", v)
	}
	expect(t, "alone again", "wireguard hi", osDial("tcp", "10.67.0.2:80"))
	eventually(t, "something came back", func() error {
		if v, _ := find(); v.Quiet {
			return fmt.Errorf("%+v", v)
		}
		return nil
	})
}

// TestRealForwarding makes sure that a bridge opens its device to a network of
// this computer, and nothing else.
func TestRealForwarding(t *testing.T) {
	exe := realExe(t)
	if !onWindows {
		// Docker has made these machines route, and refuses what is not its own.
		if out := shell("sudo sysctl -qw net.ipv4.ip_forward=0 && sudo iptables -P FORWARD ACCEPT"); out != "" {
			t.Fatal(out)
		}
	}
	first, second := wireguard(t, "nm-first", "10.68.0"), wireguard(t, "nm-second", "10.69.0")
	if _, err := vpn.Scan(exe); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"wg:nm-first", "wg:nm-second"} {
		if err := vpn.Set(exe, id, true); err != nil {
			t.Fatal(err)
		}
		defer vpn.Set(exe, id, false)
	}
	expect(t, "first tunnel", "wireguard hi", osDial("tcp", "10.68.0.2:80"))
	expect(t, "second tunnel", "wireguard hi", osDial("tcp", "10.69.0.2:80"))

	in, err := second.ListenUDPAddrPort(netip.MustParseAddrPort("10.69.0.2:9"))
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	passes := func() bool {
		out, err := first.DialUDPAddrPort(netip.AddrPort{}, netip.MustParseAddrPort("10.69.0.2:9"))
		if err != nil {
			t.Fatal(err)
		}
		defer out.Close()
		buf := make([]byte, 100)
		for in.SetReadDeadline(time.Now().Add(time.Millisecond)); ; { // late ones
			if _, _, err := in.ReadFrom(buf); err != nil {
				break
			}
		}
		for range 5 {
			out.Write([]byte("hi"))
			in.SetReadDeadline(time.Now().Add(400 * time.Millisecond))
			if _, _, err := in.ReadFrom(buf); err == nil {
				return true
			}
		}
		return false
	}
	forwarding := func(on bool, names ...string) {
		for _, n := range names {
			line := fmt.Sprintf("sudo sysctl -qw net/ipv4/conf/%s/forwarding=%d", n, map[bool]int{true: 1}[on])
			if onWindows {
				line = fmt.Sprintf("Set-NetIPInterface -InterfaceAlias '%s' -AddressFamily IPv4 -Forwarding %s", n, map[bool]string{true: "Enabled", false: "Disabled"}[on])
			}
			if out := shell(line); out != "" {
				t.Log(out)
			}
		}
	}
	if passes() {
		t.Fatal("the system itself passes packets on")
	}
	forwarding(true, "nm-first", "nm-second")
	if !passes() {
		t.Error("this test would not notice anything")
	}
	forwarding(false, "nm-second")
	t.Logf("one side is enough: %v", passes())
	forwarding(false, "nm-first")

	l := realLab(t)
	a := newApp(t, l)
	defer a.kill()
	id := a.bridge(config.Bridge{Name: "device", Kind: "device", From: "if:nm-first", To: "h", TargetHost: "nas"})
	a.run("permit")
	nas := a.bridgeOn(id).VirtualIP
	works := func() (string, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		return ask(first.DialContextTCPAddrPort(ctx, netip.MustParseAddrPort(nas+":80")))
	}
	expect(t, "the bridge", "home-nas hi", works)
	if passes() {
		t.Error("other networks are not closed with a bridge")
	}
	// The tunnel gets a new adapter.
	for _, on := range []bool{false, true} {
		if err := vpn.Set(exe, "wg:nm-first", on); err != nil {
			t.Fatal(err)
		}
	}
	expect(t, "the bridge with a new adapter", "home-nas hi", works)
	if passes() {
		t.Error("other networks are not closed with a new adapter")
	}
	a.must("bridge/remove", map[string]string{"id": id}, nil)
	a.run("permit")
	if passes() {
		t.Error("other networks are not closed after a bridge")
	}
	if _, err := works(); err == nil {
		t.Error("the removed bridge still works")
	}
}

// acrossBridges connects a network of the system with the two test networks,
// in both directions. self and far are the addresses there of this computer
// and of the other device.
func acrossBridges(t *testing.T, peer farDial, side, self, far, who string) {
	l := realLab(t)
	a := newApp(t, l)
	defer a.kill()
	eventually(t, "the app sees "+side, func() error {
		for _, n := range a.state().System {
			if n.ID == side {
				return nil
			}
		}
		return fmt.Errorf("only %+v", a.state().System)
	})
	in := freePort(t)
	out := a.bridge(config.Bridge{Name: "out", Kind: "port", From: "w", To: side, Proto: "tcp", ListenPort: 1000, TargetHost: far, TargetPort: 80})
	port := a.bridge(config.Bridge{Name: "in", Kind: "port", From: side, To: "h", Proto: "tcp", ListenPort: in, TargetHost: "nas", TargetPort: 80})
	dev := a.bridge(config.Bridge{Name: "device", Kind: "device", From: side, To: "h", TargetHost: "nas"})
	a.run("permit")
	a.bridgeOn(out)
	a.bridgeOn(port)
	nas := a.bridgeOn(dev).VirtualIP
	from := func(addr string) func() (string, error) {
		return func() (string, error) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			return ask(peer(ctx, netip.MustParseAddrPort(addr)))
		}
	}
	try := func(what, want string, f func() (string, error)) {
		t.Helper()
		var got string
		var err error
		for range 8 {
			if got, err = f(); got == want {
				t.Logf("%s: works", what)
				return
			}
			time.Sleep(time.Second)
		}
		t.Errorf("%s: got %q, %v", what, got, err)
	}
	try("Tailscale to "+who, who+" hi", func() (string, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		return ask(l.workPC.Dial(ctx, "tcp", a.state().Profiles[0].IPs[0]+":1000"))
	})
	try(who+" to Tailscale, one port", "home-nas hi", from(fmt.Sprintf("%s:%d", self, in)))
	try(who+" to Tailscale, whole device", "home-nas-81 hi", from(nas+":81"))
	for _, id := range []string{out, port, dev} {
		a.must("bridge/remove", map[string]string{"id": id}, nil)
	}
	a.run("permit")
}

// Ports of TestRealPeer in the ZeroTier network.
const (
	relayPort = 81 // connects to the address in the first line
	donePort  = 82
)

// TestRealPeer is the other computer for TestRealZeroTier. NM_REAL_PEER is its
// address in the ZeroTier network. It ends when two computers have said that
// they are done.
func TestRealPeer(t *testing.T) {
	self := os.Getenv("NM_REAL_PEER")
	if self == "" {
		t.Skip("NM_REAL_PEER is not set")
	}
	localGreeter(t, self+":80", "zerotier")
	relay, err := net.Listen("tcp", fmt.Sprintf("%s:%d", self, relayPort))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := relay.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var to string
				if _, err := fmt.Fscanln(c, &to); err != nil {
					return
				}
				addr, err := netip.ParseAddrPort(to)
				if err != nil {
					return
				}
				from := c.RemoteAddr().(*net.TCPAddr).AddrPort().Addr().Unmap()
				if addr.Addr() != from {
					t.Log(shell(fmt.Sprintf("sudo ip route replace %s via %s", addr.Addr(), from)))
				}
				out, err := net.DialTimeout("tcp", to, 5*time.Second)
				if err != nil {
					t.Logf("%s for %s: %v", to, from, err)
					return
				}
				defer out.Close()
				go io.Copy(out, c)
				io.Copy(c, out)
			}()
		}
	}()
	done, err := net.Listen("tcp", fmt.Sprintf("%s:%d", self, donePort))
	if err != nil {
		t.Fatal(err)
	}
	for seen := map[string]bool{}; len(seen) < 2; {
		c, err := done.Accept()
		if err != nil {
			t.Fatal(err)
		}
		host, _, _ := net.SplitHostPort(c.RemoteAddr().String())
		seen[host] = true
		t.Log(host, "is done")
		c.Close()
	}
}

// TestRealZeroTier uses the system's own ZeroTier, which has already joined
// the network of TestRealPeer. NM_REAL_ZT is the address of that computer.
func TestRealZeroTier(t *testing.T) {
	exe := realExe(t)
	far := os.Getenv("NM_REAL_ZT")
	if far == "" {
		t.Skip("NM_REAL_ZT is not set")
	}
	id := ""
	defer func() {
		if c, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", far, donePort), 5*time.Second); err == nil {
			c.Close()
		}
		if list, err := vpn.ZeroTier(exe, "leave", id); err != nil || len(list) != 0 {
			t.Errorf("after leaving: %+v %v", list, err)
		}
	}()
	patient := func(what string) {
		for range 12 { // two computers take a while to find each other
			if got, _ := osDial("tcp", far+":80")(); got != "" {
				break
			}
			line := "sudo zerotier-cli peers"
			if onWindows {
				line = `& 'C:\ProgramData\ZeroTier\One\zerotier-one_x64.exe' -q peers`
			}
			t.Logf("%s waits for the other computer\n%s", what, shell(line))
			time.Sleep(8 * time.Second)
		}
		expect(t, what, "zerotier hi", osDial("tcp", far+":80"))
	}
	patient("the network")
	on := func() bool {
		return slices.ContainsFunc(vpn.Find(nil).VPNs, func(v vpn.VPN) bool { return v.ID == "zt:" && v.On })
	}
	if !on() {
		t.Errorf("not found in %+v", vpn.Find(nil))
	}
	if err := vpn.Set(exe, "zt:", false); err != nil {
		t.Error(err)
	}
	if on() {
		t.Error("still on")
	}
	if _, err := osDial("tcp", far+":80")(); err == nil {
		t.Error("turned off, but the other computer still answers")
	}
	if err := vpn.Set(exe, "zt:", true); err != nil {
		t.Error(err)
	}
	patient("the network after a pause")
	list, err := vpn.ZeroTier(exe)
	if err != nil || len(list) != 1 || list[0].Status != "OK" {
		t.Fatalf("networks: %+v %v", list, err)
	}
	id = list[0].ID
	if list, err = vpn.ZeroTier(exe, "allowDNS", id, "1"); err != nil || len(list) != 1 || !list[0].DNS {
		t.Errorf("a changed option: %+v %v", list, err)
	}
	var side, self string
	for _, a := range systemAddrs() {
		if a.prefix.Contains(netip.MustParseAddr(far)) {
			side, self = "if:"+a.iface, a.prefix.Addr().String()
		}
	}
	peer := func(ctx context.Context, addr netip.AddrPort) (net.Conn, error) {
		var d net.Dialer
		c, err := d.DialContext(ctx, "tcp", fmt.Sprintf("%s:%d", far, relayPort))
		if err == nil {
			fmt.Fprintln(c, addr)
		}
		return c, err
	}
	acrossBridges(t, peer, side, self, far, "zerotier")
}
