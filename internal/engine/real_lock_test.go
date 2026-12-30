//go:build windows || linux

package engine

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wgconn "github.com/tailscale/wireguard-go/conn"
	"github.com/tailscale/wireguard-go/device"
	"github.com/tailscale/wireguard-go/tun/netstack"
	"tailscale.com/types/key"

	"golang.org/x/net/dns/dnsmessage"

	"network-mesh/internal/lock"
	"network-mesh/internal/vpn"
)

// Copies of this file play the programs that have rules.
func init() {
	do := os.Getenv("NM_REAL_DO")
	if do == "" {
		return
	}
	for _, d := range strings.Fields(do) {
		network, addr, _ := strings.Cut(d, "/")
		fmt.Println(asProgram(network, addr))
	}
	os.Exit(0)
}

const dnsQuery = "\x12\x34\x01\x00\x00\x01\x00\x00\x00\x00\x00\x00\x07example\x03com\x00\x00\x01\x00\x01"

// asProgram says who answers: a VPN by its name, a device, or the real server.
func asProgram(network, addr string) string {
	if network == "name" { // asks the system for one
		ips, err := net.LookupHost(addr)
		if err != nil {
			return "nothing"
		}
		return ips[0]
	}
	c, err := net.DialTimeout(network, addr, 4*time.Second)
	if err != nil {
		return "nothing"
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	q := "GET / HTTP/1.0\r\nHost: one.one.one.one\r\n\r\n"
	if network == "udp" {
		q = dnsQuery
	}
	io.WriteString(c, q)
	b := make([]byte, 1500)
	n, err := c.Read(b)
	s := string(b[:n])
	switch {
	case err != nil:
		return "nothing"
	case strings.HasPrefix(s, "HTTP") || strings.HasPrefix(s, dnsQuery[:2]):
		return "direct"
	}
	who, _, _ := strings.Cut(s, " ")
	return who
}

// peerAnswers has a peer answer for an address with its name. On port 5001 it sends
// as fast as it can, on port 5002 every byte comes back.
func peerAnswers(t *testing.T, stack listener4, ip netip.Addr, name string) {
	t.Helper()
	serve := func(port uint16, do func(net.Conn)) {
		t.Helper()
		ln, err := stack.ListenTCPAddrPort(netip.AddrPortFrom(ip, port))
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func() {
					defer c.Close()
					do(c)
				}()
			}
		}()
	}
	serve(80, func(c net.Conn) {
		c.Read(make([]byte, 1000))
		io.WriteString(c, name)
	})
	serve(443, func(c net.Conn) { // takes what a browser says first
		c.SetReadDeadline(time.Now().Add(time.Second))
		c.Read(make([]byte, 4000))
	})
	serve(5001, func(c net.Conn) {
		b := make([]byte, 64<<10)
		for {
			if _, err := c.Write(b); err != nil {
				return
			}
		}
	})
	serve(5002, func(c net.Conn) { io.Copy(c, c) })
	peerNames(t, stack, ip, name, nil)
}

// peerNames has a peer answer questions with its own name, and those that Windows
// passes on for programs with the address that names gives for them, if it is set.
func peerNames(t *testing.T, stack listener4, ip netip.Addr, name string, names func(string) netip.Addr) {
	t.Helper()
	pc, err := stack.ListenUDPAddrPort(netip.AddrPortFrom(ip, 53))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		b := make([]byte, 2000)
		for {
			n, from, err := pc.ReadFrom(b)
			if err != nil {
				return
			}
			var p dnsmessage.Parser
			head, err := p.Start(b[:n])
			q, qerr := p.Question()
			if names == nil || err != nil || qerr != nil || string(b[:n]) == dnsQuery {
				pc.WriteTo([]byte(name), from)
				continue
			}
			head.Response, head.RecursionAvailable = true, true
			var body dnsmessage.ResourceBody
			if a := names(strings.TrimSuffix(q.Name.String(), ".")); !a.IsValid() {
				head.RCode = dnsmessage.RCodeNameError
			} else if q.Type == dnsmessage.TypeA {
				body = &dnsmessage.AResource{A: a.As4()}
			}
			pc.WriteTo(pack(head, q, body, false), from)
		}
	}()
}

// wholeVPN is a WireGuard connection as providers hand it out: it takes the
// whole internet. Its other end answers for 1.1.1.1 with its name. more goes to
// the end of its configuration.
func wholeVPN(t *testing.T, name, network, more string) {
	t.Helper()
	wholeVPNAt(t, name, network, more, "")
}

// wholeVPNAt has its server at another address, from where something has to pass
// the packets on to peer. They have to come from the address from.
func wholeVPNAt(t *testing.T, name, network, more, server string) (from, peer string) {
	t.Helper()
	mine, theirs := key.NewNode(), key.NewNode()
	ip := netip.MustParseAddr("1.1.1.1")
	tun, stack, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr(network + ".2"), ip}, nil, 1420)
	if err != nil {
		t.Fatal(err)
	}
	myPort, port := freeUDPPort(t), freeUDPPort(t)
	dev := device.NewDevice(tun, wgconn.NewDefaultBind(), device.NewLogger(device.LogLevelError, name+" peer: "))
	t.Cleanup(dev.Close)
	from, peer = fmt.Sprintf("127.0.0.1:%d", myPort), fmt.Sprintf("127.0.0.1:%d", port)
	if server == "" {
		server = peer
	} else {
		from = fmt.Sprintf("127.0.0.1:%d", freeUDPPort(t))
	}
	if err := dev.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=%d\npublic_key=%s\nallowed_ip=0.0.0.0/0\nendpoint=%s\n",
		hexKey(theirs.Raw32()), port, hexKey(mine.Public().Raw32()), from)); err != nil {
		t.Fatal(err)
	}
	if err := dev.Up(); err != nil {
		t.Fatal(err)
	}
	peerAnswers(t, stack, ip, name)
	file := filepath.Join(t.TempDir(), name+".conf")
	conf := fmt.Sprintf("[Interface]\nPrivateKey = %s\nListenPort = %d\nAddress = %s.1/24\n\n[Peer]\nPublicKey = %s\nAllowedIPs = 0.0.0.0/0\nEndpoint = %s\nPersistentKeepalive = 5\n%s",
		b64(mine.Raw32()), myPort, network, b64(theirs.Public().Raw32()), server, more)
	if err := os.WriteFile(file, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	if !onWindows {
		if out := shell("sudo install -m 600 " + file + " /etc/wireguard/"); out != "" {
			t.Fatal(out)
		}
		return from, peer
	}
	helper := func(args ...string) {
		t.Helper()
		// As vpn.Import does, which would start this test instead of the program.
		if out, err := exec.Command(realExe(t), append([]string{"helper", "vpn"}, args...)...).CombinedOutput(); err != nil {
			t.Errorf("%v: %v: %s", args, err, out)
		}
	}
	helper("add", file)
	t.Cleanup(func() { helper("remove", "wg:"+name) })
	return from, peer
}

// TestRealLock closes the internet of the computer without a VPN and tries to
// get out in all ways. The computer has to be free again at the end.
func TestRealLock(t *testing.T) {
	exe := realExe(t)
	const name, id = "nm-lock", "wg:nm-lock"
	// One more server, which the VPN knows only by its name. It has to stay
	// open, but only for the protocol and the port of the VPN.
	wholeVPN(t, name, "10.73.0", "\n[Peer]\nPublicKey = "+b64(key.NewNode().Public().Raw32())+"\nEndpoint = dns.google:53\n")
	outside := func() string { return asProgram("tcp", "1.1.1.1:80") + " " + asProgram("udp", "1.1.1.1:53") }
	is := func(when, want string) {
		t.Helper()
		got := ""
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
			if got = outside(); got == want {
				t.Logf("%s: %s", when, got)
				return
			}
		}
		t.Errorf("%s: %q, want %q", when, got, want)
	}
	never := func(when string) {
		t.Helper()
		for range 3 {
			if got := outside(); got != "nothing nothing" {
				t.Errorf("%s: %q", when, got)
			}
		}
	}
	// A name that nobody has asked for yet.
	freshName := func() error {
		_, err := net.LookupHost(fmt.Sprintf("nm%d.github.io", time.Now().UnixNano()))
		return err
	}
	https := func() error {
		c, err := net.DialTimeout("tcp", "8.8.8.8:443", 4*time.Second)
		if err == nil {
			c.Close()
		}
		return err
	}
	do := func(windows, linux string) string {
		return shell(map[bool]string{true: windows, false: linux}[onWindows])
	}
	// Windows lists these rules without their names. The IDs are those of
	// lock.ruleID.
	const startRule = "<valuename>{3c103"
	atStart := func() string {
		file := filepath.Join(t.TempDir(), "start.xml")
		said := shell("netsh wfp show boottimepolicy file='" + file + "'")
		b, err := os.ReadFile(file)
		return fmt.Sprintln(said, err) + strings.ToLower(strings.ReplaceAll(string(b), "\x00", ""))
	}
	left := func() string {
		return do("Get-Service NetworkMeshLock -ErrorAction SilentlyContinue | Out-String; netsh wfp show filters file=- | Select-String 'Network_Mesh protection' | Select-Object -First 3 | Out-String; Select-String 'Network_Mesh servers' C:\\Windows\\System32\\drivers\\etc\\hosts | Out-String",
			"sudo nft list tables | grep network_mesh_lock; ls /etc/network-mesh/lock* /etc/systemd/system/network-mesh-lock.service 2> /dev/null; true")
	}

	is("at first", "direct direct")
	if err := errors.Join(freshName(), https()); err != nil {
		t.Fatal(err)
	}
	if s := lock.Get(); s.On || !s.Supported {
		t.Errorf("at first: %+v", s)
	}
	if err := lock.Set(exe, []string{"wg:nm-nothing"}); err == nil {
		t.Error("took a VPN that is not there")
	}
	if s := lock.Get(); s.On {
		t.Errorf("after a wrong VPN: %+v", s)
	}
	is("after a wrong VPN", "direct direct")

	start := time.Now()
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("%+v\n%s", lock.Get(), do("Get-ItemProperty HKLM:\\Software\\Network_Mesh | Out-String; Get-Service NetworkMeshLock | Out-String; Get-Content C:\\Windows\\System32\\drivers\\etc\\hosts; netsh wfp show filters file=- | Select-String -Context 0,3 'Network_Mesh protection' | Select-Object -First 40 | Out-String",
				"sudo nft list ruleset; sudo cat /etc/network-mesh/lock*.json; systemctl --no-pager status network-mesh-lock; sudo journalctl --no-pager -n 40 -u network-mesh-lock"))
		}
		if err := lock.Set(exe, nil); err != nil {
			t.Error("cannot free the computer: ", err)
		}
	})
	// Without the driver, no WireGuard network could be added later.
	driver := filepath.Join(filepath.Dir(exe), "wireguard.dll")
	if onWindows {
		do("Stop-Service NetworkMeshDriver -ErrorAction SilentlyContinue", "") // it uses the file
		if err := os.Remove(driver); err != nil && !os.IsNotExist(err) {
			t.Error(err)
		}
	}
	if err := lock.Set(exe, []string{id}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(driver); onWindows && err != nil {
		t.Error("closed without the driver of WireGuard: ", err)
	}
	t.Logf("closed after %v", time.Since(start))
	closed := func(when string) {
		t.Helper()
		never(when)
		if freshName() == nil {
			t.Errorf("%s: a name of a site gets out", when)
		}
		if https() == nil {
			t.Errorf("%s: another port of the server is open", when)
		}
		if s := lock.Get(); !s.On || !slices.Equal(s.VPNs, []string{id}) || s.Error != "" {
			t.Errorf("%s: %+v", when, s)
		}
	}
	closed("the VPN is off")
	eventually(t, "the server of the VPN stays open", func() error {
		if got := asProgram("udp", "8.8.8.8:53"); got != "direct" {
			return errors.New(got)
		}
		return nil
	})
	if _, err := net.LookupHost("dns.google"); err != nil {
		t.Errorf("the name of the server: %v", err)
	}

	set := func(on bool) {
		t.Helper()
		if err := vpn.Set(exe, id, on); err != nil {
			t.Fatal(err)
		}
	}
	defer vpn.Set(exe, id, false) // may be off already
	// What was opened through the VPN must not go on directly without it.
	long := func() func() {
		udp, err := net.ListenUDP("udp4", nil)
		if err != nil {
			t.Fatal(err)
		}
		to := net.UDPAddrFromAddrPort(netip.MustParseAddrPort("1.1.1.1:53"))
		b := make([]byte, 1500)
		say := func() string {
			udp.WriteToUDP([]byte(dnsQuery), to)
			udp.SetReadDeadline(time.Now().Add(3 * time.Second))
			n, _, _ := udp.ReadFromUDP(b)
			return string(b[:n])
		}
		if got := say(); got != name {
			t.Errorf("a long UDP conversation begins with %q", got)
		}
		tcp, err := net.DialTimeout("tcp", "1.1.1.1:80", 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		return func() {
			t.Helper()
			for range 3 {
				if got := say(); got != "" {
					t.Errorf("a long UDP conversation goes on without the VPN: %q", got)
				}
			}
			tcp.SetDeadline(time.Now().Add(3 * time.Second))
			io.WriteString(tcp, "GET / HTTP/1.0\r\n\r\n")
			if n, _ := tcp.Read(b); n > 0 {
				t.Errorf("a long TCP connection goes on without the VPN: %q", b[:n])
			}
			tcp.Close()
			udp.Close()
		}
	}
	for range 2 {
		set(true)
		is("the VPN is on", name+" "+name)
		goesOn := long()
		set(false)
		goesOn()
		closed("the VPN is off again")
	}

	// GitHub takes away a machine that it does not hear from for a minute or two.
	breathe := func() {
		t.Helper()
		if err := lock.Open(exe, true); err != nil {
			t.Fatal(err)
		}
		is("open for a moment", "direct direct")
		time.Sleep(20 * time.Second)
		if err := lock.Open(exe, false); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Second)
		closed("closed after a moment")
	}
	breathe()

	// Whatever happens to the service, the rules stay.
	do("taskkill /F /FI 'SERVICES eq NetworkMeshLock'", "sudo systemctl kill -s KILL network-mesh-lock")
	never("the service was killed")
	eventually(t, "the service is back", func() error {
		if out := do("(Get-Service NetworkMeshLock).Status", "systemctl is-active network-mesh-lock"); !strings.EqualFold(out, "running") && out != "active" {
			return errors.New(out)
		}
		return nil
	})
	do("Stop-Service NetworkMeshLock", "sudo systemctl stop network-mesh-lock")
	never("the service was stopped")
	if s := lock.Get(); !s.On || s.Error != lock.Stopped {
		t.Errorf("the service was stopped: %+v", s)
	}
	if !onWindows { // as at the start of the computer
		shell("sudo nft delete table inet network_mesh_lock")
		is("without the rules", "direct direct")
	}
	do("Start-Service NetworkMeshLock", "sudo systemctl start network-mesh-lock")
	time.Sleep(2 * time.Second)
	closed("the service has started")
	breathe()
	if onWindows {
		out := atStart()
		if n := strings.Count(out, startRule); n < 10 {
			t.Errorf("%d rules for the start of Windows: %d bytes: %s", n, len(out), out[:min(len(out), 3000)])
		} else {
			t.Logf("%d rules for the start of Windows", n)
		}
	} else {
		shell("sudo nft delete table inet network_mesh_lock") // as firewalls that clear everything
		time.Sleep(4 * time.Second)
		closed("after somebody removed the rules")
	}

	if err := lock.Open(exe, true); err != nil {
		t.Fatal(err)
	}
	is("open for a while", "direct direct")
	opened := time.Now()
	eventually(t, "a name while open", freshName)
	if d := time.Since(opened); d > 10*time.Second {
		t.Errorf("names only came after %v", d)
	} else {
		t.Logf("names came after %v", d)
	}
	time.Sleep(15 * time.Second) // as in breathe
	if s := lock.Get(); !s.On || time.Until(time.Unix(s.Open, 0)) < lock.OpenTime-time.Minute {
		t.Errorf("open for a while: %+v", s)
	}
	if err := lock.Open(exe, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	closed("closed before the time is over")

	if err := lock.Set(exe, nil); err != nil {
		t.Fatal(err)
	}
	is("without the protection", "direct direct")
	if err := errors.Join(freshName(), https()); err != nil {
		t.Error(err)
	}
	if s := lock.Get(); s.On || s.Error != "" {
		t.Errorf("without the protection: %+v", s)
	}
	if onWindows && strings.Contains(atStart(), startRule) {
		t.Error("the rules for the start of Windows are left")
	}
	if out := left(); out != "" {
		t.Errorf("left in the system: %s", out)
	}

	// The way out for when this program is broken uses nothing of it.
	if err := lock.Set(exe, []string{id}); err != nil {
		t.Fatal(err)
	}
	never("closed once more")
	do(`& '`+filepath.Join(filepath.Dir(exe), "restore-internet.exe")+`' /S | Out-Null; "exit code $LASTEXITCODE"`, "sudo netmost-restore-internet")
	is("after Restore the internet", "direct direct")
	if s := lock.Get(); s.On || s.Error != "" {
		t.Errorf("after Restore the internet: %+v", s)
	}
	if onWindows && strings.Contains(atStart(), startRule) {
		t.Error("Restore the internet has left the rules for the start of Windows")
	}
	if out := left(); out != "" {
		t.Errorf("Restore the internet has left: %s", out)
	}
}
