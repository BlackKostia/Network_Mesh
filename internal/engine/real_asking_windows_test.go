package engine

import (
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	wgconn "github.com/tailscale/wireguard-go/conn"
	"github.com/tailscale/wireguard-go/device"
	"github.com/tailscale/wireguard-go/tun/netstack"
	"tailscale.com/types/key"

	"network-mesh/internal/config"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/vpn"
)

// namedVPN is a WireGuard connection with a name server at network.2.
func namedVPN(t *testing.T, name, network, allowed string, names func(string) netip.Addr) {
	t.Helper()
	mine, theirs, server := key.NewNode(), key.NewNode(), netip.MustParseAddr(network+".2")
	tun, stack, err := netstack.CreateNetTUN([]netip.Addr{server}, nil, 1420)
	if err != nil {
		t.Fatal(err)
	}
	myPort, port := freeUDPPort(t), freeUDPPort(t)
	dev := device.NewDevice(tun, wgconn.NewDefaultBind(), device.NewLogger(device.LogLevelError, name+" peer: "))
	t.Cleanup(dev.Close)
	if err := dev.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=%d\npublic_key=%s\nallowed_ip=0.0.0.0/0\nendpoint=127.0.0.1:%d\n", hexKey(theirs.Raw32()), port, hexKey(mine.Public().Raw32()), myPort)); err != nil {
		t.Fatal(err)
	}
	if err := dev.Up(); err != nil {
		t.Fatal(err)
	}
	peerNames(t, stack, server, name, names)
	file := filepath.Join(t.TempDir(), name+".conf")
	conf := fmt.Sprintf("[Interface]\nPrivateKey = %s\nListenPort = %d\nAddress = %s.1/24\nDNS = %s\n\n[Peer]\nPublicKey = %s\nAllowedIPs = %s\nEndpoint = 127.0.0.1:%d\nPersistentKeepalive = 5\n",
		b64(mine.Raw32()), myPort, network, server, b64(theirs.Public().Raw32()), allowed, port)
	if err := os.WriteFile(file, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	helper := func(args ...string) {
		t.Helper()
		if out, err := exec.Command(realExe(t), append([]string{"helper", "vpn"}, args...)...).CombinedOutput(); err != nil {
			t.Errorf("%v: %v: %s", args, err, out)
		}
	}
	helper("add", file)
	t.Cleanup(func() { helper("remove", "wg:"+name) })
}

// TestRealAsking looks at the packets that leave the computer: which names of
// sites does the usual provider see while programs have VPNs of their own?
func TestRealAsking(t *testing.T) {
	exe := realExe(t)
	const internal = ".nm-corp-check.com"
	always := func(ip string) func(string) netip.Addr {
		return func(string) netip.Addr { return netip.MustParseAddr(ip) }
	}
	namedVPN(t, "nm-ask1", "10.74.1", "0.0.0.0/0", always("203.0.113.1"))
	namedVPN(t, "nm-ask2", "10.74.2", "0.0.0.0/0", always("203.0.113.2"))
	// A VPN of a company: only its own network, and names that only it knows.
	namedVPN(t, "nm-corp", "10.74.3", "10.74.3.0/24", func(name string) netip.Addr {
		if strings.HasSuffix(name, internal) {
			return netip.MustParseAddr("203.0.113.3")
		}
		return netip.Addr{}
	})
	l := realLab(t)
	a := newApp(t, l)
	image, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	put := func(name string) string {
		file := filepath.Join(dir, name, name+".exe")
		os.MkdirAll(filepath.Dir(file), 0o755)
		if err := os.WriteFile(file, image, 0o755); err != nil {
			t.Fatal(err)
		}
		return file
	}
	one, two, other := put("Гра"), put("two"), put("other")
	n := 0
	// fresh is a name that exists and that nobody has asked for yet.
	fresh := func(what string) string {
		n++
		return fmt.Sprintf("nm-%s-%d-%d.github.io", what, n, time.Now().Unix())
	}
	run := func(file, do string) string {
		c := exec.Command(file)
		c.Env = append(os.Environ(), "NM_REAL_DO="+do)
		out, err := c.CombinedOutput()
		if err != nil {
			return err.Error()
		}
		return strings.Join(strings.Fields(string(out)), " ")
	}
	is := func(when, file, name, want string) {
		t.Helper()
		start := time.Now()
		got := run(file, "name/"+name)
		if want == "direct" && strings.HasPrefix(got, "185.199.") || want == "direct6" && strings.HasPrefix(got, "2606:50c0:") {
			got = want
		}
		if got != want {
			t.Errorf("%s: %s gets %q for %s, want %q", when, filepath.Base(file), got, name, want)
		}
		t.Logf("%s: %s, %s: %s in %v", when, filepath.Base(file), name, got, time.Since(start).Round(time.Millisecond))
	}
	soon := func(what string, f func() error) { t.Helper(); eventually(t, what, f) }
	state := func(id, want string) {
		t.Helper()
		soon("names of "+id+" are "+want, func() error {
			for _, p := range a.state().Programs {
				if p.ID == id && p.State == "on" && p.Names == want {
					return nil
				}
			}
			return fmt.Errorf("%+v", a.state().Programs)
		})
	}
	// watch returns what questions left by the cable while do ran.
	cable := regexp.MustCompile(`> (\S+)\.(53|5353|5355|137): `)
	server := shell("(Get-DnsClientServerAddress -AddressFamily IPv4 | Where-Object { $_.ServerAddresses -and $_.InterfaceAlias -notlike 'nm-*' } | Select-Object -First 1).ServerAddresses[0]")
	watch := func(do func()) (sites, around string) {
		t.Helper()
		etl := filepath.Join(dir, "p.etl")
		shell("pktmon filter remove; pktmon filter add -p 53; pktmon filter add -p 5353; pktmon filter add -p 5355; pktmon start --capture --pkt-size 0 --file-name '" + etl + "'")
		do()
		time.Sleep(time.Second)
		shell("pktmon stop; pktmon etl2txt '" + etl + "' -o '" + etl + ".txt' -v 3")
		b, err := os.ReadFile(etl + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.ReplaceAll(string(b), "\x00", ""), "\n") {
			m := cable.FindStringSubmatch(line)
			switch {
			case m == nil:
			case m[2] != "53":
				around += line + "\n"
			case !strings.HasPrefix(m[1], "10.74.") && !strings.HasPrefix(m[1], "127."): // not inside a VPN
				sites += line + "\n"
			}
		}
		return sites, around
	}
	sees := func(when, seen, name string, want bool) {
		t.Helper()
		if got := strings.Contains(seen, name); got != want {
			t.Errorf("%s: the provider sees %s: %v, want %v\n%s", when, name, got, want, seen)
		}
	}
	rule := func(file, net string) string {
		t.Helper()
		var saved struct{ ID string }
		a.must("program/save", config.Program{Name: filepath.Base(file), Command: `"` + file + `"`, Net: net}, &saved)
		return saved.ID
	}
	set := func(id string, on bool) {
		t.Helper()
		if err := vpn.Set(exe, id, on); err != nil {
			t.Fatal(err)
		}
	}
	t.Log("the usual server:", server)

	name := fresh("before")
	seen, _ := watch(func() { is("before", one, name, "direct") })
	sees("before", seen, name, true) // or the test sees nothing at all

	first, second := rule(one, "wg:nm-ask1"), rule(two, "wg:nm-ask2")
	a.run("permit")
	for _, id := range []string{"wg:nm-ask1", "wg:nm-ask2"} {
		if err := vpn.SetOnly(exe, id, true); err != nil {
			t.Fatal(err)
		}
		set(id, true)
	}
	state(first, netsetup.NamesOn)
	state(second, netsetup.NamesOn)
	time.Sleep(3 * time.Second)

	secret, secret2, open := fresh("one"), fresh("two"), fresh("open")
	seen, around := watch(func() {
		is("on", one, secret, "203.0.113.1")
		is("on", two, secret2, "203.0.113.2")
		is("on", other, open, "direct")
		run(other, "name/nmprinter.local name/nmprinter")
		for range 20 { // one after another, as a program does that starts
			is("on, many", one, fresh("one-more"), "203.0.113.1")
		}
	})
	sees("on", seen, secret, false)
	sees("on", seen, secret2, false)
	sees("on", seen, "nm-one-more", false)
	sees("on", seen, open, true)
	if !strings.Contains(around, "nmprinter.local") || !strings.Contains(around, ".5355: ") {
		t.Errorf("devices around are not asked for their names: %s", around)
	}

	set("wg:nm-corp", true)
	time.Sleep(3 * time.Second)
	for i := range 20 { // the answers to IPv4 and IPv6 come in any order
		is("with a VPN of a company", other, fmt.Sprintf("wiki%d%s", i, internal), "203.0.113.3")
	}
	is("with a VPN of a company", other, fresh("open"), "direct")
	is("with a VPN of a company", one, fresh("one"), "203.0.113.1")
	set("wg:nm-corp", false)

	set("wg:nm-ask1", false)
	soon("the VPN is off", func() error {
		for _, p := range a.state().Programs {
			if p.ID == first && p.State == "waiting" {
				return nil
			}
		}
		return fmt.Errorf("%+v", a.state().Programs)
	})
	secret, both := fresh("off"), fresh("both")
	seen, _ = watch(func() {
		is("the VPN is off", one, secret, "nothing")
		is("the VPN is off", one, both, "nothing")
	})
	sees("the VPN is off", seen, secret, false)
	sees("the VPN is off", seen, both, false)
	// Windows may remember for a moment that nobody has answered.
	start := time.Now()
	for !strings.HasPrefix(run(other, "name/"+both), "185.199.") && time.Since(start) < 10*time.Second {
		time.Sleep(200 * time.Millisecond)
	}
	is("the VPN is off, another program wants the same", other, both, "direct")
	t.Logf("that took %v", time.Since(start))
	is("the VPN is off", two, fresh("two"), "203.0.113.2")
	set("wg:nm-ask1", true)
	state(first, netsetup.NamesOn)
	is("the VPN is back", one, fresh("one"), "203.0.113.1")

	// Without the app Windows asks by itself again, and it also asks the servers of
	// VPNs that are only for chosen programs.
	back := func(got string) bool {
		return strings.HasPrefix(got, "185.199.") || strings.HasPrefix(got, "203.0.113.")
	}
	rules := func() string {
		return shell("(Get-ChildItem HKLM:\\SYSTEM\\CurrentControlSet\\Services\\Dnscache\\Parameters\\DnsPolicyConfig -ErrorAction SilentlyContinue | Measure-Object).Count")
	}
	if r := rules(); r == "0" {
		t.Error("there are no rules while the app runs")
	}
	// An app that hangs must not leave the computer without names.
	if err := freeze(a.cmd.Process.Pid, true); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	for got := ""; ; {
		if got = run(other, "name/"+fresh("hangs")); back(got) {
			t.Logf("the app hangs: names work again after %v", time.Since(start))
			break
		}
		if time.Since(start) > time.Minute {
			t.Errorf("the app hangs: %q", got)
			break
		}
	}
	if err := freeze(a.cmd.Process.Pid, false); err != nil {
		t.Fatal(err)
	}
	a.kill()
	time.Sleep(time.Second)
	if got := run(other, "name/"+fresh("gone")); !back(got) {
		t.Errorf("the app is gone: %q", got)
	}
	if r := rules(); r != "0" {
		t.Errorf("%s rules are left without the app", r)
	}
	a.start()
	a.ready()
	state(first, netsetup.NamesOn)
	time.Sleep(3 * time.Second)
	is("the app is back", one, fresh("one"), "203.0.113.1")

	// So must a service that is killed.
	shell("Stop-Process -Force -Id (Get-CimInstance Win32_Service -Filter \"Name='NetworkMeshNet'\").ProcessId")
	start = time.Now()
	for {
		if back(run(other, "name/"+fresh("killed"))) {
			t.Logf("the service was killed: names work again after %v", time.Since(start))
			break
		}
		if time.Since(start) > time.Minute {
			t.Error("the service was killed: no names")
			break
		}
	}
	state(first, netsetup.NamesOn)
	time.Sleep(3 * time.Second)
	is("the service is back", one, fresh("one"), "203.0.113.1")

	// What Windows asks with encryption nobody can read, so it stays as it is.
	alias := shell("(Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Where-Object RouteMetric -lt 9000 | Select-Object -First 1).InterfaceAlias")
	const plain = "netsh dns delete encryption server=1.1.1.1; Set-DnsClientServerAddress -InterfaceAlias '%s' -ResetServerAddresses; Clear-DnsClientCache"
	t.Cleanup(func() { shell(fmt.Sprintf(plain, alias)) }) // or the tests after this one have no names
	t.Log(shell("Set-DnsClientServerAddress -InterfaceAlias '" + alias + "' -ServerAddresses 1.1.1.1; netsh dns add encryption server=1.1.1.1 dohtemplate=https://cloudflare-dns.com/dns-query autoupgrade=yes udpfallback=no; netsh dns show encryption server=1.1.1.1; Get-ChildItem -Recurse HKLM:\\SYSTEM\\CurrentControlSet\\Services\\Dnscache\\Parameters\\DohWellKnownServers, HKLM:\\SYSTEM\\CurrentControlSet\\Services\\Dnscache\\InterfaceSpecificParameters | Where-Object Name -match '1\\.1\\.1\\.1|Doh' | Out-String -Width 200"))
	state(first, netsetup.NamesEncrypted)
	secret = fresh("encrypted")
	seen, _ = watch(func() { run(one, "name/"+secret) })
	sees("with encryption", seen, secret, false)
	t.Log(shell(fmt.Sprintf(plain, alias)))
	state(first, netsetup.NamesOn)

	// Somebody else has a rule for all names.
	const key = `'HKLM:\SYSTEM\CurrentControlSet\Services\Dnscache\Parameters\DnsPolicyConfig\{11111111-2222-3333-4444-555555555555}'`
	t.Cleanup(func() { shell("Remove-Item -ErrorAction SilentlyContinue " + key) })
	shell("New-Item -Force " + key + " | Out-Null; New-ItemProperty " + key + " -Name Version -PropertyType DWord -Value 1; New-ItemProperty " + key + " -Name Name -PropertyType MultiString -Value '.'; New-ItemProperty " + key + " -Name GenericDNSServers -PropertyType String -Value '" + server + "'; New-ItemProperty " + key + " -Name ConfigOptions -PropertyType DWord -Value 8")
	state(first, netsetup.NamesOthers)
	is("another program answers for all names", other, fresh("others"), "direct")
	shell("Remove-Item " + key)
	state(first, netsetup.NamesOn)

	a.must("program/remove", map[string]string{"id": first}, nil)
	a.must("program/remove", map[string]string{"id": second}, nil)
	a.run("permit")
	if got := run(one, "name/"+fresh("end")); !back(got) {
		t.Errorf("all rules are gone: %q", got)
	}
	if r := rules(); r != "0" {
		t.Errorf("%s rules are left", r)
	}
}
