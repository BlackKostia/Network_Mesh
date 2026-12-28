package engine

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"network-mesh/internal/config"
	"network-mesh/internal/lock"
	"network-mesh/internal/vpn"
)

// freeze stops a process where it is, as the sleep of a computer does.
func freeze(pid int, on bool) error {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err == nil {
		p := windows.Tokenprivileges{PrivilegeCount: 1}
		p.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
		windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr("SeDebugPrivilege"), &p.Privileges[0].Luid)
		windows.AdjustTokenPrivileges(token, false, &p, 0, nil, nil)
		token.Close()
	}
	h, err := windows.OpenProcess(windows.PROCESS_SUSPEND_RESUME, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	name := map[bool]string{true: "NtSuspendProcess", false: "NtResumeProcess"}[on]
	if st, _, _ := windows.NewLazySystemDLL("ntdll.dll").NewProc(name).Call(uintptr(h)); st != 0 {
		return windows.NTStatus(st)
	}
	return nil
}

// TestRealPrograms starts real browsers with a network of their own.
func TestRealPrograms(t *testing.T) {
	realExe(t)
	l := realLab(t)
	a := newApp(t, l)

	var mu sync.Mutex
	seen := map[string][]string{} // user agents by path
	site := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path] = append(seen[r.URL.Path], r.UserAgent())
		mu.Unlock()
		fmt.Fprint(w, "<h1>hello</h1>")
	})
	came := func(path string) error {
		mu.Lock()
		defer mu.Unlock()
		if len(seen[path]) == 0 {
			return errors.New("nobody came")
		}
		return nil
	}
	ln, err := l.homePC.Listen("tcp", ":8088")
	if err != nil {
		t.Fatal(err)
	}
	go http.Serve(ln, site)
	// A site outside the network, on this computer.
	var self string
	for _, x := range systemAddrs() {
		if ip := x.prefix.Addr(); ip.Is4() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() {
			self = ip.String()
		}
	}
	out, err := net.Listen("tcp", self+":0")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	go http.Serve(out, site)

	quote := func(s string) string { return `"` + s + `"` }
	for name, command := range map[string]string{
		"chrome":  quote(`C:\Program Files\Google\Chrome\Application\chrome.exe`) + " --headless=new --disable-gpu",
		"edge":    quote(`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`) + " --headless=new --disable-gpu",
		"firefox": quote(`C:\Program Files\Mozilla Firefox\firefox.exe`) + " --headless",
		"curl":    `C:\Windows\System32\curl.exe -sS --max-time 20`,
	} {
		if exe := strings.Trim(strings.Split(command, " -")[0], `"`); !fileExists(exe) {
			t.Errorf("%s is not on this machine", exe)
			continue
		}
		start := func(url string, direct bool) (stop func() string) {
			t.Helper()
			var saved struct{ ID string }
			a.must("program/save", config.Program{Name: name, Command: command + " " + url, Net: "h", Direct: direct}, &saved)
			c := exec.Command(a.exe, "-dir", a.dir, "run", saved.ID)
			var text strings.Builder
			c.Stdout, c.Stderr = &text, &text
			c.WaitDelay = time.Second
			if err := c.Start(); err != nil {
				t.Fatal(err)
			}
			return func() string {
				exec.Command("taskkill", "/T", "/F", "/PID", fmt.Sprint(c.Process.Pid)).Run()
				c.Wait()
				a.must("program/remove", map[string]string{"id": saved.ID}, nil)
				return text.String()
			}
		}
		try := func(what, url, path string, direct, want bool) {
			t.Helper()
			stop := start(url+path, direct)
			var err error
			wait := 40 * time.Second
			if !want {
				wait = 8 * time.Second
			}
			for end := time.Now().Add(wait); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
				if err = came(path); err == nil {
					break
				}
			}
			if said := stop(); (err == nil) != want {
				t.Errorf("%s, %s: %v\n%s", name, what, err, said)
			}
		}
		try("a site of the network", "http://nas.home-net.example.net:8088", "/in-"+name, false, true)
		try("a site outside, permitted", "http://"+out.Addr().String(), "/out-"+name, true, true)
		try("a site outside, refused", "http://"+out.Addr().String(), "/leak-"+name, false, false)
	}
	t.Logf("%v", seen)
}

func fileExists(path string) bool { _, err := os.Stat(path); return err == nil }

// TestRealOpenVPN uses OpenVPN and its window with a server on this computer.
func TestRealOpenVPN(t *testing.T) {
	exe := realExe(t)
	dir := t.TempDir()
	certificates(t, dir)
	write := func(file, text string) string {
		path := filepath.Join(dir, file)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const openvpn = `C:\Program Files\OpenVPN\bin\openvpn.exe`
	// Once the server could not take its port ("Access is denied"), so it gets
	// another one then.
	var c *exec.Cmd
	var said strings.Builder
	var ended chan error
	port := 0
	for try := 1; ; try++ {
		port = freeUDPPort(t)
		server := write("server.conf", fmt.Sprintf("dev tun\nwindows-driver tap-windows6\ntopology subnet\nserver 10.68.0.0 255.255.255.0\nproto udp\nlocal 127.0.0.1\nport %d\ndh none\nca ca.crt\ncert server.crt\nkey server.key\nkeepalive 5 20\npush \"redirect-gateway def1\"\nverb 3\n", port))
		c = exec.Command(openvpn, "--config", server)
		c.Dir = dir
		c.Stdout, c.Stderr = &said, &said
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		ended = make(chan error, 1)
		go func(c *exec.Cmd, ended chan error) { ended <- c.Wait() }(c, ended)
		select {
		case err := <-ended:
			t.Logf("the server on port %d has ended: %v\n%s\n%s", port, err, said.String(), shell("netsh int ipv4 show excludedportrange protocol=udp"))
			if try == 3 {
				t.Fatal("no server")
			}
			said.Reset()
			continue
		case <-time.After(5 * time.Second):
		}
		break
	}
	const name, id = "nm-ovpn", "ovpn:nm-ovpn"
	log := filepath.Join(os.Getenv("USERPROFILE"), "OpenVPN", "log", name+".log")
	defer func() {
		c.Process.Kill()
		<-ended
		exec.Command("taskkill", "/F", "/IM", "openvpn-gui.exe").Run()
		if t.Failed() {
			b, _ := os.ReadFile(log)
			t.Logf("server:\n%s\nclient:\n%s\n%s", said.String(), b, shell("Get-NetAdapter -IncludeHidden | Format-Table Name,InterfaceDescription,Status; Get-Process openvpn*; Get-Service OpenVPN*"))
		}
	}()
	file := write(name+".ovpn", fmt.Sprintf("client\ndev tun\nproto udp\nremote 127.0.0.1 %d\nnobind\nremote-cert-tls server\nca ca.crt\ncert client.crt\nkey client.key\nverb 3\n", port))

	// As its own window imports a file. Network_Mesh itself no longer gives it any.
	own := filepath.Join(os.Getenv("USERPROFILE"), "OpenVPN", "config", name)
	if err := os.MkdirAll(own, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{name + ".ovpn", "ca.crt", "client.crt", "client.key"} {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err == nil {
			err = os.WriteFile(filepath.Join(own, f), b, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	var ce *config.Error
	if _, err := vpn.Import(file); !errors.As(err, &ce) || ce.Code != "vpn_name_taken" {
		t.Errorf("a second time: %v", err)
	}
	find := func() (v vpn.VPN) {
		for _, v = range vpn.Find(nil).VPNs {
			if v.ID == id {
				return v
			}
		}
		return vpn.VPN{}
	}
	if v := find(); v.ID == "" || v.On {
		t.Errorf("after the import: %+v", v)
	}
	// The server sends the whole internet through itself. Only chosen programs
	// may follow that, or this computer would lose its internet.
	if err := vpn.SetOnly(exe, id, true); err != nil {
		t.Fatal(err)
	}
	if v := find(); !v.CanOnly || !v.Only {
		t.Errorf("only for chosen programs: %+v", v)
	}
	if err := vpn.Set(exe, id, true); err != nil {
		t.Fatal(err)
	}
	eventually(t, "OpenVPN is on", func() error {
		if v := find(); !v.On || len(v.Devs) != 1 {
			return fmt.Errorf("%+v", v)
		}
		return nil
	})
	if !slices.ContainsFunc(systemAddrs(), func(a sysAddr) bool { return a.prefix.Addr().String() == "10.68.0.2" && a.iface == find().Devs[0] }) {
		t.Errorf("%+v does not have the address: %+v", find(), systemAddrs())
	}
	eventually(t, "the route that only chosen programs take", func() error {
		out := shell("Get-NetRoute -AddressFamily IPv4 -InterfaceAlias '" + find().Devs[0] + "' | ForEach-Object { $_.DestinationPrefix + ' ' + $_.RouteMetric }")
		if !strings.Contains(out, "0.0.0.0/0 9") || strings.Contains(out, "0.0.0.0/1 ") {
			return errors.New(out)
		}
		return nil
	})
	if c, err := net.DialTimeout("tcp", "1.1.1.1:443", 10*time.Second); err != nil {
		t.Errorf("the rest of the computer: %v", err)
	} else {
		c.Close()
	}
	if lines, err := vpn.Log(id); err != nil || len(lines) < 5 {
		t.Errorf("log: %d lines, %v", len(lines), err)
	}
	if err := vpn.Set(exe, id, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "OpenVPN is off", func() error {
		if v := find(); v.On {
			return fmt.Errorf("%+v", v)
		}
		return nil
	})
	if err := vpn.SetOnly(exe, id, false); err != nil {
		t.Error(err)
	}
	was, _ := os.ReadFile(file)
	now, _ := os.ReadFile(filepath.Join(os.Getenv("USERPROFILE"), "OpenVPN", "config", name, name+".ovpn"))
	if find().Only || string(was) != string(now) {
		t.Errorf("the settings after a change there and back:\n%s", now)
	}
	// The end of OpenVPN together with the computer leaves such a log.
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, append(b, "\nInitialization Sequence Completed\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if v := find(); v.On {
		t.Errorf("on after a crash: %+v", v)
	}
	os.WriteFile(log, b, 0o600)
	lockOpenVPN(t, exe, id)
	if err := vpn.Remove(id); err != nil {
		t.Error(err)
	}
	if v := find(); v.ID != "" || fileExists(filepath.Join(os.Getenv("USERPROFILE"), "OpenVPN", "config", name)) {
		t.Errorf("still there: %+v", v)
	}

	// One for all users of the computer, which Windows has to ask about.
	all := `C:\Program Files\OpenVPN\config\nm-all.ovpn`
	if err := os.WriteFile(all, []byte("client\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(all)
	if out, err := exec.Command(exe, "helper", "vpn", "remove", "ovpn:nm-all").CombinedOutput(); err == nil || !fileExists(all) {
		t.Errorf("removed as if it were ours: %s", out)
	}
	old := vpn.Program // it would start this test instead of the program
	defer func() { vpn.Program = old }()
	vpn.Program = func() (string, error) { return exe, nil }
	if err := vpn.Remove("ovpn:nm-all"); err != nil || fileExists(all) {
		t.Errorf("it stays: %v", err)
	}
}

// lockOpenVPN closes the internet without this VPN. Its server leads nowhere, so
// what goes into the VPN gets no answer, and what is closed fails at once.
func lockOpenVPN(t *testing.T, exe, id string) {
	refused := func(want bool) func() error {
		return func() error {
			c, err := net.DialTimeout("tcp", "1.1.1.1:443", 3*time.Second)
			if err == nil {
				c.Close()
				return errors.New("it gets out")
			}
			if errors.Is(err, windows.WSAEACCES) != want {
				return err
			}
			return nil
		}
	}
	defer func() {
		if err := lock.Set(exe, nil); err != nil {
			t.Error(err)
		}
	}()
	if err := lock.Set(exe, []string{id}); err != nil {
		t.Error(err)
		return
	}
	eventually(t, "closed while OpenVPN is off", refused(true))
	if err := vpn.Set(exe, id, true); err != nil {
		t.Error(err)
		return
	}
	eventually(t, "open through OpenVPN", refused(false))
	if err := vpn.Set(exe, id, false); err != nil {
		t.Error(err)
	}
	eventually(t, "closed after OpenVPN", refused(true))

	// Whoever changes the file cannot open one more server with it.
	file := filepath.Join(os.Getenv("USERPROFILE"), "OpenVPN", "config", "nm-ovpn", "nm-ovpn.ovpn")
	was, err := os.ReadFile(file)
	if err != nil {
		t.Error(err)
		return
	}
	defer os.WriteFile(file, was, 0o600)
	if err := os.WriteFile(file, append(slices.Clone(was), "\nremote 1.1.1.1 443 tcp\n"...), 0o600); err != nil {
		t.Error(err)
	}
	if s := lock.Get(); !slices.Equal(s.Changed, []string{id}) {
		t.Errorf("after a change: %+v", s)
	}
	for range 25 {
		time.Sleep(time.Second)
		if err := refused(true)(); err != nil {
			t.Fatalf("a changed file opens a server: %v", err)
		}
	}
	if err := lock.Set(exe, []string{id}); err != nil {
		t.Error(err)
	}
	if c, err := net.DialTimeout("tcp", "1.1.1.1:443", 5*time.Second); err != nil {
		t.Errorf("the administrator has agreed to the new server: %v", err)
	} else {
		c.Close()
	}
	if s := lock.Get(); len(s.Changed) > 0 {
		t.Errorf("after the administrator agreed: %+v", s)
	}
}

// certificates makes ca.crt and the certificates and keys of a server and a
// client.
func certificates(t *testing.T, dir string) {
	t.Helper()
	save := func(file, kind string, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, file), pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: b}), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var ca *x509.Certificate
	var caKey *ecdsa.PrivateKey
	for i, name := range []string{"ca", "server", "client"} {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		c := &x509.Certificate{
			SerialNumber: big.NewInt(int64(i + 1)), Subject: pkix.Name{CommonName: name},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
			BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature,
		}
		switch name {
		case "ca":
			c.IsCA, c.KeyUsage = true, x509.KeyUsageCertSign
			ca, caKey = c, k
		case "server":
			c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		case "client":
			c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		}
		b, err := x509.CreateCertificate(rand.Reader, c, ca, &k.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		save(name+".crt", "CERTIFICATE", b)
		if b, err = x509.MarshalPKCS8PrivateKey(k); err != nil {
			t.Fatal(err)
		}
		save(name+".key", "PRIVATE KEY", b)
	}
}
