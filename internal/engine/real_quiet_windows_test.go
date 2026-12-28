package engine

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"network-mesh/internal/elevate"
	"network-mesh/internal/lock"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/vpn"
)

// These tests need a Windows that asks for confirmations, which the machines of
// GitHub do not. NM_QUIET says that this is one, and that somebody refuses each
// question after a few seconds.

// countQuestions counts the questions of Windows from now on.
func countQuestions(t *testing.T) func() int {
	var n atomic.Int32
	seen := map[uint32]bool{}
	go func() {
		for {
			if s, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0); err == nil {
				e := windows.ProcessEntry32{}
				e.Size = uint32(unsafe.Sizeof(e))
				for err = windows.Process32First(s, &e); err == nil; err = windows.Process32Next(s, &e) {
					if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), "consent.exe") && !seen[e.ProcessID] {
						seen[e.ProcessID] = true
						n.Add(1)
					}
				}
				windows.CloseHandle(s)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	return func() int { return int(n.Swap(0)) }
}

func TestRealQuiet(t *testing.T) {
	if os.Getenv("NM_QUIET") != "admin" {
		t.Skip("needs a Windows that asks")
	}
	exe := realExe(t)
	vpn.Program = func() (string, error) { return exe, nil }
	if windows.GetCurrentProcessToken().IsElevated() {
		t.Fatal("this runs with all rights already")
	}
	if asks, can := elevate.Asks(); asks || !can {
		t.Errorf("asks %v, can choose %v", asks, can)
	}
	asked := countQuestions(t)
	step := func(what string, f func() error) {
		t.Helper()
		start := time.Now()
		err := f()
		n := asked()
		t.Logf("%s: %v, %d questions, error %v", what, time.Since(start).Round(time.Millisecond), n, err)
		if err != nil || n != 0 {
			t.Errorf("%s: %d questions, %v", what, n, err)
		}
	}
	const id = "wg:nm-quiet"
	file := filepath.Join(t.TempDir(), "nm-quiet.conf")
	conf := "[Interface]\nPrivateKey = " + strings.Repeat("A", 42) + "E=\nAddress = 10.91.0.1/24\n[Peer]\nPublicKey = " + strings.Repeat("B", 42) + "A=\nAllowedIPs = 10.91.0.0/24\nEndpoint = 192.0.2.1:51820\n"
	if err := os.WriteFile(file, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	on := func() bool {
		return slices.ContainsFunc(vpn.Find(nil).VPNs, func(v vpn.VPN) bool { return v.ID == id && v.On })
	}
	step("add", func() error { _, err := vpn.Import(file); return err })
	step("on", func() error { return vpn.Set(exe, id, true) })
	if !on() {
		t.Error("it is not on")
	}
	var s vpn.Settings
	step("settings", func() (err error) { s, err = vpn.Get(id); return err })
	if s.WireGuard == nil {
		t.Fatal("no settings")
	}
	step("change", func() error { s.WireGuard.MTU = 1300; return vpn.Save(s) })
	if vpn.Trial(id) == 0 {
		t.Error("the change is not on trial")
	}

	// The keys keep their question, and the change is still on trial after it.
	if k, err := vpn.Secrets(id); !errors.Is(err, elevate.ErrDeclined) || k.Private != "" {
		t.Errorf("keys without a yes: %v", err)
	}
	if n := asked(); n != 1 {
		t.Errorf("%d questions for the keys", n)
	}
	if vpn.Trial(id) == 0 {
		t.Error("the refused question has ended the trial")
	}
	vpn.Keep(id)
	step("settings again", func() (err error) { s, err = vpn.Get(id); return err })
	if s.WireGuard == nil || s.WireGuard.MTU != 1300 {
		t.Errorf("%+v", s.WireGuard)
	}
	step("only chosen programs", func() error { return vpn.SetOnly(exe, id, true) })
	step("all programs", func() error { return vpn.SetOnly(exe, id, false) })
	step("no internet without it", func() error { return lock.Set(exe, []string{id}) })
	step("the internet for a while", func() error { return lock.Open(exe, true) })
	step("protection off", func() error { return lock.Set(exe, nil) })
	step("adapter", func() error {
		return netsetup.Request(exe, netsetup.Plan{Addr: "198.18.0.1/15"})
	})
	step("no adapter", func() error { return netsetup.Request(exe, netsetup.Plan{}) })

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "nm"}, NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ov := filepath.Join(t.TempDir(), "Мій офіс.ovpn")
	text := "client\ndev tun\nremote 192.0.2.1 1194 udp\nauth-user-pass\n<ca>\n" + string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})) + "</ca>\n"
	if err := os.WriteFile(ov, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	var ovID string
	step("add OpenVPN", func() (err error) { ovID, err = vpn.Import(ov); return err })
	step("remove OpenVPN", func() error { return vpn.Remove(ovID) })

	// One of another program, which was there before the test.
	const other = `C:\Program Files\OpenVPN\config\nm-other.ovpn`
	if err := vpn.Remove("ovpn:nm-other"); !errors.Is(err, elevate.ErrDeclined) {
		t.Errorf("removing one of another program: %v", err)
	}
	if n := asked(); n != 1 {
		t.Errorf("%d questions for one of another program", n)
	}
	if _, err := os.Stat(other); err != nil {
		t.Error(err)
	}

	// The service has ended by itself then.
	time.Sleep(2*time.Minute + 15*time.Second)
	if out := shell("(Get-Service NetworkMeshQuiet).Status"); !strings.Contains(out, "Stopped") {
		t.Errorf("the service is %s", out)
	}
	step("off", func() error { return vpn.Set(exe, id, false) })
	if on() {
		t.Error("it is still on")
	}
	if !vpn.CanReturn(id) {
		t.Error("it cannot come back by itself")
	}
	step("return", func() error { return vpn.Return(exe, id) })
	if !on() {
		t.Error("it has not come back")
	}
	step("off again", func() error { return vpn.Set(exe, id, false) })
	step("remove", func() error { return vpn.Remove(id) })

	// What is not in the list is not done.
	for _, args := range [][]string{{"helper", "desktop", "on"}, {"helper", "vpn", "clear"}, {"helper", "vpn", "removeother", "wg:nm-none"}, {"helper", "vpn", "alone", "wg:nm-none"}, {"helper", "net", "remove"}} {
		if _, done, err := elevate.Quietly(args...); done || err != nil {
			t.Errorf("%q: %v %v", args, done, err)
		}
	}
	if left, _ := filepath.Glob(`C:\Windows\Temp\network-mesh-ask-*`); len(left) > 0 {
		t.Errorf("left: %v", left)
	}

	setup, err := filepath.Abs(os.Getenv("NM_SETUP"))
	if err != nil {
		t.Fatal(err)
	}
	mark := filepath.Join(filepath.Dir(exe), "uninstall.exe") // the installer writes it anew
	before, err := os.Stat(mark)
	if err != nil {
		t.Fatal(err)
	}
	out, done, err := elevate.Quietly("install-update", setup, os.Getenv("NM_PROOF"))
	t.Logf("update: %q %v %v", out, done, err) // the installer ends the service that would answer
	if !done {
		t.Fatal("the update was not taken")
	}
	eventually(t, "the program is open again", func() error {
		now, err := os.Stat(mark)
		if err != nil {
			return err
		}
		if !now.ModTime().After(before.ModTime()) || shell("(Get-Process network-mesh -ErrorAction SilentlyContinue).Id") == "" {
			return errors.New("not yet")
		}
		return nil
	})
	if n := asked(); n != 0 {
		t.Errorf("%d questions for the update", n)
	}
}

// TestRealNotQuiet runs where the service must refuse: as a user who is no
// administrator, and from another folder.
func TestRealNotQuiet(t *testing.T) {
	if os.Getenv("NM_QUIET") != "refuse" {
		t.Skip("needs a Windows that asks")
	}
	if asks, can := elevate.Asks(); !asks || can {
		t.Errorf("asks %v, can choose %v", asks, can)
	}
	if out, done, err := elevate.Quietly("helper", "vpn", "scan"); done || err != nil {
		t.Errorf("%q %v %v", out, done, err)
	}
	t.Log(shell("whoami; (Get-Service NetworkMeshQuiet).Status"))
}
