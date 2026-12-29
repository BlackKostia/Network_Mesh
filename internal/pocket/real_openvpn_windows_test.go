package pocket

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"network-mesh/internal/config"
	"network-mesh/internal/lock"
	"network-mesh/internal/ovpn"
	"network-mesh/internal/vpn"
)

const openvpnFolder = `C:\Program Files\Network_Mesh\OpenVPN`

func power(line string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", line)
	// The modules of a newer PowerShell do not work in this one.
	c.Env = slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(strings.ToUpper(v), "PSMODULEPATH=") })
	out, err := c.CombinedOutput()
	if err != nil {
		return strings.TrimSpace(string(out)) + " [" + err.Error() + "]"
	}
	return strings.TrimSpace(string(out))
}

// until waits for something that takes a while on a real computer.
func until(t *testing.T, what string, f func() error) {
	t.Helper()
	err := f()
	for end := time.Now().Add(40 * time.Second); err != nil && time.Now().Before(end); err = f() {
		time.Sleep(300 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

// talk says something to a host of a test network, see host.
func talk(addr string) (string, error) {
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return "", err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintln(c, "hi")
	return bufio.NewReader(c).ReadString('\n')
}

// ownOpenVPN is a connection in the installed program.
type ownOpenVPN struct {
	*testing.T
	exe, id string
}

func (o ownOpenVPN) find() vpn.VPN {
	o.Helper()
	l := vpn.Find(nil)
	i := slices.IndexFunc(l.VPNs, func(v vpn.VPN) bool { return v.ID == o.id })
	if i < 0 {
		o.Fatalf("%s is not in %+v", o.id, l.VPNs)
	}
	return l.VPNs[i]
}

func (o ownOpenVPN) set(on bool) {
	o.Helper()
	start := time.Now()
	if err := vpn.Set(o.exe, o.id, on); err != nil {
		o.Fatalf("%s on %v: %v\n%s", o.id, on, err, power("Get-WinEvent -LogName System,Application -MaxEvents 30 | Format-List TimeCreated,ProviderName,Message"))
	}
	o.Logf("%s on %v after %v", o.id, on, time.Since(start))
}

func (o ownOpenVPN) until(what string, ok func(vpn.VPN) bool) vpn.VPN {
	o.Helper()
	var v vpn.VPN
	until(o.T, o.id+" "+what, func() error {
		if v = o.find(); !ok(v) {
			return fmt.Errorf("%+v %+v", v, v.Asks)
		}
		return nil
	})
	return v
}

func isOn(v vpn.VPN) bool    { return v.On && len(v.Devs) == 1 }
func isOff(v vpn.VPN) bool   { return !v.On && v.Wait == "" }
func isAsked(v vpn.VPN) bool { return v.Asks != nil }

func (o ownOpenVPN) says(when, addr, want string) {
	o.Helper()
	until(o.T, addr+" "+when, func() error {
		got, err := talk(addr)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(got, want) {
			return fmt.Errorf("%q", got)
		}
		return nil
	})
}

// TestRealOwnOpenVPN uses OpenVPN on a computer that has no other program for
// it. The servers are here, but their networks exist only in this process, so
// whatever answers has come through a tunnel.
func TestRealOwnOpenVPN(t *testing.T) {
	exe := os.Getenv("NM_REAL_EXE")
	if exe == "" {
		t.Skip("NM_REAL_EXE is not set")
	}
	if _, err := os.Stat(`C:\Program Files\OpenVPN`); err == nil {
		t.Error("the official program is there already, so this proves less")
	}
	vpn.Program = func() (string, error) { return exe, nil }
	defer func() {
		if !t.Failed() {
			return
		}
		logs, _ := filepath.Glob(openvpnFolder + `\logs\*\log.txt`)
		for _, f := range logs {
			b, _ := os.ReadFile(f)
			t.Logf("%s:\n%s", f, b)
		}
		t.Log(power("Get-Service NetworkMesh* | Format-Table Name,Status; Get-NetAdapter -IncludeHidden | Format-Table Name,InterfaceDescription,Status; Get-Process openvpn* | Format-Table Name,Id; icacls '" + openvpnFolder + `\*'; Get-WinEvent -LogName System,Application -MaxEvents 30 | Format-List TimeCreated,ProviderName,Message`))
	}()
	dir := t.TempDir()
	add := func(name, text string) ownOpenVPN {
		t.Helper()
		file := filepath.Join(dir, name+".ovpn")
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		id, err := vpn.Import(file)
		if err != nil || id != "ovpn:"+name {
			t.Fatal(id, err)
		}
		t.Cleanup(func() { vpn.Remove(id) })
		t.Logf("%s is added after %v", name, time.Since(start))
		return ownOpenVPN{t, exe, id}
	}

	u, text := newOpenVPN(t, []netip.Prefix{netip.MustParsePrefix("10.50.0.0/24")}, "plant.example")
	host(t, u, "10.8.0.1", "gateway", "plant.example")
	host(t, u, "10.50.0.5", "inside", "")
	one := add("Робота (офіс)", text+"up C:\\Windows\\System32\\calc.exe\n")
	var ce *config.Error
	if _, err := vpn.Import(filepath.Join(dir, "Робота (офіс).ovpn")); !errors.As(err, &ce) || ce.Code != "vpn_name_taken" {
		t.Errorf("the same name again: %v", err)
	}
	if v := one.find(); !isOff(v) || !v.Remove || !v.CanOnly || v.Auto != "no" {
		t.Errorf("new: %+v", v)
	}
	if out := power("icacls '" + openvpnFolder + `\nets\*'`); strings.Contains(out, "Users") || strings.Contains(out, "Everyone") {
		t.Error("others can read the keys:", out)
	}

	// The login: a wrong one, then the right one.
	one.set(true)
	if v := one.until("asks", isAsked); v.Asks.Kind != "login" || v.On || v.Asks.Wrong {
		t.Errorf("%+v %+v", v, v.Asks)
	}
	if err := vpn.Answer(one.id, ovpn.Answer{User: "kostia", Password: "wrong", Remember: true}); !errors.As(err, &ce) || ce.Code != "vpn_login" {
		t.Fatal(err)
	}
	one.until("asks again", func(v vpn.VPN) bool { return v.Asks != nil && v.Asks.Wrong && v.Asks.User == "kostia" })
	if err := vpn.Answer(one.id, ovpn.Answer{User: "kostia", Password: "secret word", Remember: true}); err != nil {
		t.Fatal(err)
	}
	v := one.until("is on", isOn)
	if !v.Saved || v.Auto != "yes" {
		t.Errorf("%+v", v)
	}
	works := func(when string) {
		t.Helper()
		one.says(when, "10.8.0.1:80", "gateway hi")
		one.says(when, "10.50.0.5:80", "inside hi")
	}
	works("at first")
	until(t, "names of the network", func() error {
		if a, err := net.LookupHost("x.plant.example"); err != nil || !slices.Contains(a, "10.8.0.1") {
			return fmt.Errorf("%v %v", a, err)
		}
		return nil
	})
	lines, err := vpn.Log(one.id)
	if err != nil || len(lines) < 5 {
		t.Errorf("log: %d lines, %v", len(lines), err)
	}
	log := strings.Join(lines, "\n")
	t.Logf("%s through %v", one.id, v.Devs)
	if !strings.Contains(log, "ovpn-dco device") {
		t.Errorf("not the fast driver:\n%s", log)
	}
	if out := power(`Get-CimInstance Win32_Process -Filter "Name='openvpn.exe'" | ForEach-Object { (Invoke-CimMethod -InputObject $_ -MethodName GetOwner).User }`); !strings.EqualFold(out, "LOCAL SERVICE") {
		t.Errorf("the engine runs as %q", out)
	}

	// A second one at the same time, with a login in a file.
	u2, text2 := newOpenVPNAt(t, "10.9.0", []netip.Prefix{netip.MustParsePrefix("10.51.0.0/24")}, "home.example")
	host(t, u2, "10.51.0.5", "second", "")
	os.WriteFile(filepath.Join(dir, "login.txt"), []byte("kostia\r\nsecret word\r\n"), 0o600)
	two := add("nm-two", strings.Replace(text2, "auth-user-pass", "auth-user-pass login.txt", 1))
	two.set(true)
	if w := two.until("is on", isOn); w.Devs[0] == v.Devs[0] {
		t.Errorf("both through %v", w.Devs)
	}
	two.says("next to the first", "10.51.0.5:80", "second hi")
	works("next to the second")

	// A connection that has to go through the other driver.
	u3, text3 := newOpenVPNAt(t, "10.10.0", []netip.Prefix{netip.MustParsePrefix("10.52.0.0/24")}, "tap.example")
	host(t, u3, "10.52.0.5", "third", "")
	three := add("nm-tap", strings.Replace(text3, "auth-user-pass", "auth-user-pass login.txt\ndisable-dco", 1))
	three.set(true)
	three.until("is on", isOn)
	three.says("through the other driver", "10.52.0.5:80", "third hi")
	three.set(false)

	// Off and on again needs nobody.
	one.set(false)
	if v := one.until("is off", isOff); v.Auto != "no" {
		t.Errorf("%+v", v)
	}
	if s, err := talk("10.50.0.5:80"); err == nil {
		t.Errorf("off, but there is %q", s)
	}
	two.says("after the first is off", "10.51.0.5:80", "second hi")
	one.set(true)
	one.until("is on with the remembered login", isOn)
	works("again")

	helper := func(word string) {
		t.Helper()
		if out, err := exec.Command(exe, "helper", "vpn", word).CombinedOutput(); err != nil {
			t.Errorf("%s: %v: %s", word, err, out)
		}
	}
	two.set(false)
	helper("pause")
	one.until("is paused", isOff)
	helper("resume")
	one.until("is back after an update", isOn)
	works("after an update")
	if v := two.find(); !isOff(v) {
		t.Errorf("an update has turned on what was off: %+v", v)
	}

	// The service of this program and OpenVPN's own one die.
	for _, name := range []string{"openvpn", "openvpnserv"} {
		power("Stop-Process -Force -Name " + name)
		one.until("is on after the end of "+name, func(v vpn.VPN) bool { return isOn(v) })
		works("after the end of " + name)
	}

	// The computer sleeps: the engine and the service stand still, and the
	// server has given up long before they go on.
	// After the end of openvpnserv, openvpn itself may just be starting again.
	var helpers string
	until(t, "the engine and the service run", func() error {
		helpers = power(`(Get-CimInstance Win32_Service -Filter "Name LIKE 'NetworkMeshOpenVPN$%' AND State='Running'").ProcessId; (Get-Process openvpn -ErrorAction SilentlyContinue).Id`)
		if f := strings.Fields(helpers); len(f) < 2 || slices.ContainsFunc(f, func(s string) bool { _, err := strconv.Atoi(s); return err != nil }) {
			return errors.New(helpers)
		}
		return nil
	})
	freeze(t, strings.Fields(helpers), true)
	time.Sleep(75 * time.Second)
	freeze(t, strings.Fields(helpers), false)
	works("after a sleep")

	lockedOpenVPN(t, one)
	works("after the lock")

	if err := vpn.SetOnly(exe, one.id, true); err != nil {
		t.Fatal(err)
	}
	if v := one.until("is on again", isOn); !v.Only {
		t.Errorf("only for chosen programs: %+v", v)
	}
	until(t, "the route that only chosen programs take", func() error {
		if out := power("Get-NetRoute -AddressFamily IPv4 -InterfaceAlias '" + one.find().Devs[0] + "' | ForEach-Object { $_.DestinationPrefix + ' ' + $_.RouteMetric }"); !strings.Contains(out, "0.0.0.0/0 9") {
			return errors.New(out)
		}
		return nil
	})
	if err := vpn.SetOnly(exe, one.id, false); err != nil {
		t.Fatal(err)
	}
	if v := one.until("is on for all", isOn); v.Only {
		t.Errorf("%+v", v)
	}

	// Somebody without any rights turns it off and on.
	plainUser(t, one.id)
	works("after a plain user")

	// The settings: on trial, undone, kept, and wrong ones.
	set, err := vpn.Get(one.id)
	if err != nil {
		t.Fatal(err)
	}
	if set.User != "kostia" || set.Password != "" || !strings.HasPrefix(set.Remote, labIP+":") || strings.Contains(set.Text, "PRIVATE") || strings.Contains(set.Text, "calc") {
		t.Errorf("%+v", set)
	}
	inside := func(want bool) {
		t.Helper()
		until(t, fmt.Sprintf("the server's routes are taken: %v", want), func() error {
			if _, err := talk("10.50.0.5:80"); (err == nil) != want {
				return errors.New("not yet")
			}
			return nil
		})
	}
	set.IgnoreRoutes = true
	if err := vpn.Save(set); err != nil {
		t.Fatal(err)
	}
	if n := vpn.Trial(one.id); n < 20 {
		t.Errorf("%d s are left", n)
	}
	inside(false)
	if err := vpn.Undo(one.id); err != nil {
		t.Error(err)
	}
	inside(true)
	set.IgnoreRoutes, set.Routes = false, []string{"10.53.0.0/24"}
	if err := vpn.Save(set); err != nil {
		t.Fatal(err)
	}
	vpn.Keep(one.id)
	if out := power("Get-NetRoute -DestinationPrefix 10.53.0.0/24 | ForEach-Object InterfaceAlias"); !strings.Contains(out, one.until("is on", isOn).Devs[0]) {
		t.Errorf("the own route: %s", out)
	}
	set.Password = "wrong"
	if err := vpn.Save(set); !errors.As(err, &ce) || ce.Code != "vpn_reverted" {
		t.Errorf("a wrong password: %v", err)
	}
	works("after a wrong password")

	// A login that is forgotten is asked for again.
	if err := vpn.ForgetLogin(one.id); err != nil {
		t.Error(err)
	}
	one.set(false)
	one.set(true)
	one.until("asks after the login is forgotten", isAsked)
	one.set(false)
	one.until("is off instead of an answer", isOff)

	if err := vpn.Remove(one.id); err != nil {
		t.Fatal(err)
	}
	if left := power("Get-Service 'NetworkMeshOpenVPN$*' | ForEach-Object Name"); strings.Contains(left, "$n-") {
		t.Errorf("left: %s", left)
	}
	if files, _ := filepath.Glob(openvpnFolder + `\nets\n-*`); len(files) > 0 {
		t.Errorf("left: %v", files)
	}
}

// freeze stops processes where they are, as the sleep of a computer does.
func freeze(t *testing.T, pids []string, on bool) {
	t.Helper()
	if len(pids) < 2 {
		t.Errorf("only %v run", pids)
	}
	// These processes belong to another account.
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err == nil {
		p := windows.Tokenprivileges{PrivilegeCount: 1}
		p.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
		windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr("SeDebugPrivilege"), &p.Privileges[0].Luid)
		windows.AdjustTokenPrivileges(token, false, &p, 0, nil, nil)
		token.Close()
	}
	name := map[bool]string{true: "NtSuspendProcess", false: "NtResumeProcess"}[on]
	for _, s := range pids {
		pid, err := strconv.ParseUint(s, 10, 32)
		if err != nil {
			t.Fatal(pids, err)
		}
		h, err := windows.OpenProcess(windows.PROCESS_SUSPEND_RESUME, false, uint32(pid))
		if err != nil {
			t.Fatal(pid, err)
		}
		if r, _, _ := windows.NewLazySystemDLL("ntdll.dll").NewProc(name).Call(uintptr(h)); r != 0 {
			t.Errorf("%s: %#x", name, r)
		}
		windows.CloseHandle(h)
	}
}

// lockedOpenVPN closes the internet except through this network. The network
// itself does not lead there, so what is let into it gets no answer, and what
// is closed fails at once.
func lockedOpenVPN(t *testing.T, o ownOpenVPN) {
	t.Helper()
	defer func() {
		if err := lock.Set(o.exe, nil); err != nil {
			t.Error(err)
		}
	}()
	if err := lock.Set(o.exe, []string{o.id}); err != nil {
		t.Error(err)
		return
	}
	closed := func() error {
		c, err := net.DialTimeout("tcp", "1.1.1.1:443", 3*time.Second)
		if err == nil {
			c.Close()
			return errors.New("it gets out")
		}
		if !errors.Is(err, windows.WSAEACCES) {
			return err
		}
		return nil
	}
	until(t, "closed around the network", closed)
	o.says("while the rest is closed", "10.50.0.5:80", "inside hi")
	o.set(false)
	until(t, "closed while the network is off", closed)
	o.set(true)
	o.until("is on while the rest is closed", isOn)
	o.says("connected while the rest is closed", "10.50.0.5:80", "inside hi")
}

const plainNote = `C:\Users\Public\nm-plain.txt`

// plainUser has a new user of the computer run TestPlainUser.
func plainUser(t *testing.T, id string) {
	t.Helper()
	self, _ := os.Executable()
	b, err := os.ReadFile(self)
	if err == nil {
		err = os.WriteFile(`C:\Users\Public\nm-plain.exe`, b, 0o755)
	}
	if err == nil {
		err = os.WriteFile(plainNote, []byte(id), 0o666)
	}
	if err != nil {
		t.Error(err)
		return
	}
	out := power(`$p = ConvertTo-SecureString ('Plain-' + [guid]::NewGuid()) -AsPlainText -Force; New-LocalUser nm-plain -Password $p | Out-Null; Add-LocalGroupMember -SID S-1-5-32-545 -Member nm-plain; icacls ` + plainNote + ` /grant 'nm-plain:M' | Out-Null
$c = [pscredential]::new('nm-plain', $p)
$r = Start-Process -PassThru -Credential $c -WorkingDirectory C:\Users\Public -RedirectStandardError C:\Users\Public\nm-err.txt -RedirectStandardOutput C:\Users\Public\nm-out.txt C:\Users\Public\nm-plain.exe '-test.run=^TestPlainUser$','-test.v','-test.timeout=90s'
if (-not $r.WaitForExit(100000)) { 'it does not end'; $r.Kill() }
$said = Get-Content -Raw ` + plainNote + `; $said
if ($said -ne 'fine') { Get-Content -Raw C:\Users\Public\nm-out.txt, C:\Users\Public\nm-err.txt }
Remove-LocalUser nm-plain`)
	if out != "fine" {
		t.Errorf("a user without rights: %s", out)
	}
}

// TestPlainUser runs as a user without any rights, see plainUser.
func TestPlainUser(t *testing.T) {
	b, err := os.ReadFile(plainNote)
	if err != nil {
		t.Skip("not asked for")
	}
	id := string(b)
	said := func() string {
		if windows.GetCurrentProcessToken().IsElevated() {
			return "it has rights"
		}
		for _, on := range []bool{false, true} {
			t.Log("on", on)
			if err := vpn.Set("no-such-program.exe", id, on); err != nil {
				return fmt.Sprintf("on %v: %v", on, err)
			}
			for try := 0; ; try++ {
				l := vpn.Find(nil).VPNs
				i := slices.IndexFunc(l, func(v vpn.VPN) bool { return v.ID == id })
				if i >= 0 && (on && isOn(l[i]) || !on && isOff(l[i])) {
					break
				}
				if try == 100 {
					return fmt.Sprintf("on %v: %+v", on, l)
				}
				time.Sleep(300 * time.Millisecond)
			}
		}
		if files, err := filepath.Glob(openvpnFolder + `\nets\*\*`); len(files) > 0 {
			return fmt.Sprint("it sees ", files, err)
		}
		return "fine"
	}()
	if err := os.WriteFile(plainNote, []byte(said), 0o666); err != nil {
		t.Fatal(err)
	}
}

// TestRealOldOpenVPN connects to a server of long ago, which OpenVPN's engine
// itself plays, and to things that cannot work.
func TestRealOldOpenVPN(t *testing.T) {
	exe := os.Getenv("NM_REAL_EXE")
	if exe == "" {
		t.Skip("NM_REAL_EXE is not set")
	}
	vpn.Program = func() (string, error) { return exe, nil }
	dir := t.TempDir()
	_, text := newOpenVPN(t, nil, "x.example")
	file := filepath.Join(dir, "nm-nobody.ovpn")
	os.WriteFile(file, []byte(strings.Replace(text, "remote-cert-tls server", "remote-cert-tls server\ntls-version-min 9.9", 1)), 0o600)
	id, err := vpn.Import(file)
	if err != nil {
		t.Fatal(err)
	}
	defer vpn.Remove(id)
	var ce *config.Error
	if err := vpn.Set(exe, id, true); !errors.As(err, &ce) || ce.Code != "vpn_failed" || !strings.Contains(ce.Detail, "tls-version-min") {
		t.Errorf("a wrong file: %v", err)
	}
	o := ownOpenVPN{t, exe, id}
	time.Sleep(22 * time.Second)
	if v := o.find(); !isOff(v) || v.Auto != "no" {
		t.Errorf("after an error: %+v", v)
	}

	// The server only knows a cipher of 1993, and the file does not say so.
	ca, cert, key, ccert, ckey := openvpnCerts()
	for name, text := range map[string]string{"ca.crt": ca, "server.crt": cert, "server.key": key, "client.crt": ccert, "client.key": ckey} {
		os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600)
	}
	bin := openvpnFolder + `\engine\bin\`
	if out, err := exec.Command(bin+"tapctl.exe", "create", "--hwid", `root\tap0901`, "--name", "nm-old-server").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	defer exec.Command(bin+"tapctl.exe", "delete", "nm-old-server").Run()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := pc.LocalAddr().(*net.UDPAddr).Port
	pc.Close()
	legacy := strings.ReplaceAll(openvpnFolder+`\engine\ssl\modules\legacy.dll`, `\`, `\\`)
	os.WriteFile(filepath.Join(dir, "server.conf"), []byte(fmt.Sprintf("dev tun\ndev-node nm-old-server\nwindows-driver tap-windows6\ntopology subnet\nserver 10.69.0.0 255.255.255.0\nlocal 127.0.0.1\nport %d\nproviders \"%s\" default\ndata-ciphers BF-CBC\ncipher BF-CBC\ndh none\nca ca.crt\ncert server.crt\nkey server.key\nkeepalive 5 20\nverb 3\n", port, legacy)), 0o600)
	server := exec.Command(bin+"openvpn.exe", "--config", "server.conf")
	server.Dir = dir
	var said strings.Builder
	server.Stdout, server.Stderr = &said, &said
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	file = filepath.Join(dir, "nm-old.ovpn")
	os.WriteFile(file, []byte(fmt.Sprintf("client\ndev tun\nremote 127.0.0.1 %d udp\nca ca.crt\ncert client.crt\nkey client.key\n", port)), 0o600)
	id, err = vpn.Import(file)
	if err != nil {
		t.Fatal(err)
	}
	defer vpn.Remove(id)
	defer func() {
		server.Process.Kill()
		server.Wait()
		if t.Failed() {
			lines, _ := vpn.Log(id)
			t.Logf("server:\n%s\nclient:\n%s", said.String(), strings.Join(lines, "\n"))
		}
	}()
	o.id = id
	o.set(true)
	o.until("is on with the old cipher", isOn)
}
