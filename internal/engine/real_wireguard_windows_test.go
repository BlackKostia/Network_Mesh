package engine

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/ringlogger"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"

	"network-mesh/internal/config"
	"network-mesh/internal/vpn"
)

// TestRealOwnWireGuard uses WireGuard on a computer that has no other program
// for it, and changes its settings.
func TestRealOwnWireGuard(t *testing.T) {
	exe := realExe(t)
	if _, err := os.Stat(`C:\Program Files\WireGuard`); err == nil {
		t.Error("the official program is there already, so this proves less")
	}
	vpn.Program = func() (string, error) { return exe, nil }
	const name, id = "nm-own", "wg:nm-own"
	_, file := farWireGuard(t, name, "10.73.0")
	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	code := func(what, want string, err error) {
		t.Helper()
		var ce *config.Error
		if !errors.As(err, &ce) || ce.Code != want {
			t.Errorf("%s: %v, want %s", what, err, want)
		}
	}
	start := time.Now()
	if got, err := vpn.Import(file); err != nil || got != id {
		t.Fatal(got, err)
	}
	t.Logf("added after %v", time.Since(start))
	defer vpn.Remove(id)
	_, err = vpn.Import(file)
	code("the same name again", "vpn_name_taken", err)
	dir := `C:\Program Files\Network_Mesh\WireGuard`
	defer func() {
		if t.Failed() {
			var b strings.Builder
			err := ringlogger.DumpTo(filepath.Join(dir, "log.bin"), &b, false)
			t.Logf("%v %s", err, b.String()[max(0, b.Len()-6000):])
		}
	}()
	files, err := os.ReadDir(dir)
	if err != nil || !slices.ContainsFunc(files, func(f os.DirEntry) bool { return f.Name() == name+".conf.dpapi" }) || slices.ContainsFunc(files, func(f os.DirEntry) bool { return f.Name() == name+".conf" }) {
		t.Errorf("%v %v", files, err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, name+".conf.dpapi")); err != nil || strings.Contains(string(b), "PrivateKey") {
		t.Errorf("not encrypted: %v", err)
	}
	if out := shell("icacls '" + dir + `\*'`); strings.Contains(out, "Users") || strings.Contains(out, "Everyone") {
		t.Error(out)
	}

	find := func() vpn.VPN {
		t.Helper()
		l := vpn.Find(nil)
		if l.Hidden {
			t.Error("it asks for a search")
		}
		i := slices.IndexFunc(l.VPNs, func(v vpn.VPN) bool { return v.ID == id })
		if i < 0 {
			t.Fatalf("not found in %+v", l.VPNs)
		}
		return l.VPNs[i]
	}
	if v := find(); v.On || !v.Edit || !v.Ask || !v.Remove || v.Open || v.Auto == "yes" {
		t.Errorf("new: %+v", v)
	}
	set := func(on bool) {
		t.Helper()
		start := time.Now()
		if err := vpn.Set(exe, id, on); err != nil {
			t.Fatalf("on %v: %v\n%s", on, err, shell("Get-WinEvent -LogName System -MaxEvents 20 | Format-List TimeCreated,ProviderName,Message"))
		}
		t.Logf("on %v after %v", on, time.Since(start))
	}
	works := func(when string) {
		t.Helper()
		expect(t, "the tunnel "+when, "wireguard hi", osDial("tcp", "10.73.0.2:80"))
	}
	mtu := func(when string, want int) {
		t.Helper()
		eventually(t, "the MTU "+when, func() error {
			// Go's own number is that of the adapter, which stays. PowerShell
			// can take longer to answer than a change is on trial.
			ifi, err := net.InterfaceByName(name)
			if err != nil {
				return err
			}
			luid, err := winipcfg.LUIDFromIndex(uint32(ifi.Index))
			if err != nil {
				return err
			}
			ip, err := luid.IPInterface(windows.AF_INET)
			if err != nil {
				return err
			}
			if ip.NLMTU != uint32(want) {
				return fmt.Errorf("%d, want %d", ip.NLMTU, want)
			}
			return nil
		})
	}
	set(true)
	works("at first")
	if v := find(); !v.On || v.Auto != "yes" || !slices.Equal(v.Devs, []string{name}) {
		t.Errorf("running: %+v", v)
	}

	s, err := vpn.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if w := s.WireGuard; !s.Basic || w == nil || !slices.Equal(w.Addresses, []string{"10.73.0.1/24"}) || len(w.Peers) != 1 || w.Peers[0].KeepAlive != 5 || w.PrivateKey != "" {
		t.Fatalf("%+v %+v", s, w)
	}
	if k, err := vpn.Secrets(id); err != nil || k.Private == "" || !strings.Contains(string(text), "PrivateKey = "+k.Private+"\n") {
		t.Errorf("another key, %v", err)
	}
	if err := vpn.Save(s); err != nil || vpn.Trial(id) != 0 {
		t.Errorf("nothing was changed, but: %v, trial %d", err, vpn.Trial(id))
	}

	change := func(when string, value uint32) {
		t.Helper()
		s.WireGuard.MTU = value
		if err := vpn.Save(s); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if n := vpn.Trial(id); n < 30 || n > vpn.TrialSeconds {
			t.Errorf("%s: %d s are left", when, n)
		}
		mtu(when, int(value))
		works(when)
	}
	change("after a change", 1300)
	if err := vpn.Undo(id); err != nil || vpn.Trial(id) != 0 {
		t.Error(err, vpn.Trial(id))
	}
	mtu("after the change is undone", 1420)
	change("after a second change", 1310)
	vpn.Keep(id)
	if n := vpn.Trial(id); n != 0 {
		t.Errorf("%d s are left after the word", n)
	}
	change("after a third change", 1320)
	vpn.UndoAll() // the program ends
	mtu("after the program has ended", 1310)
	works("after the program has ended")
	s.WireGuard.MTU = 1330
	if err := vpn.Save(s); err != nil { // the old session is gone
		t.Fatal(err)
	}
	mtu("before the time is over", 1330)
	time.Sleep(vpn.TrialSeconds * time.Second)
	mtu("when the time is over", 1310)
	works("when the time is over")
	s.WireGuard.MTU = 1310

	// What is wrong changes nothing.
	peer := s.WireGuard.Peers[0]
	for endpoint, want := range map[string]string{"127.0.0.1": "vpn_endpoint", "a\nPostUp = calc\nx:1": "vpn_endpoint", "no-such-name.invalid:51820": "vpn_reverted"} {
		s.WireGuard.Peers[0].Endpoint = endpoint
		code(fmt.Sprintf("%q", endpoint), want, vpn.Save(s))
		if vpn.Trial(id) != 0 {
			t.Errorf("%q is on trial", endpoint)
		}
	}
	s.WireGuard.Peers[0] = peer
	works("after wrong settings")
	if now, err := vpn.Get(id); err != nil || now.WireGuard.Peers[0].Endpoint != peer.Endpoint {
		t.Errorf("%+v %v", now.WireGuard, err)
	}

	// As the installer does it.
	helper := func(word string) {
		t.Helper()
		if out, err := exec.Command(exe, "helper", "vpn", word).CombinedOutput(); err != nil {
			t.Errorf("%s: %v: %s", word, err, out)
		}
	}
	helper("pause")
	if v := find(); v.On {
		t.Errorf("paused: %+v", v)
	}
	helper("resume")
	works("after an update")
	change("before an update", 1340)
	helper("pause") // ends the session too
	time.Sleep(5 * time.Second)
	if v := find(); v.On {
		t.Errorf("a session has started the tunnel again: %+v", v)
	}
	helper("resume")
	mtu("after an update in the middle of a change", 1310)
	works("after an update in the middle of a change")

	if err := vpn.SetOnly(exe, id, true); err != nil {
		t.Fatal(err)
	}
	if v := find(); !v.On || !v.Only {
		t.Errorf("only for chosen programs: %+v", v)
	}
	if err := vpn.SetOnly(exe, id, false); err != nil {
		t.Fatal(err)
	}
	if v := find(); !v.On || v.Only {
		t.Errorf("for all again: %+v", v)
	}
	works("for all again")

	set(false)
	if v := find(); v.On || v.Auto == "yes" {
		t.Errorf("off: %+v", v)
	}
	// The address of a tunnel that has just ended may still be there.
	loopback, err := winipcfg.LUIDFromIndex(1)
	if err != nil {
		t.Fatal(err)
	}
	taken := netip.MustParsePrefix("10.73.0.1/32")
	if err := loopback.AddIPAddress(taken); err != nil {
		t.Fatal(err)
	}
	freed := make(chan error)
	go func() {
		time.Sleep(3 * time.Second)
		freed <- loopback.DeleteIPAddress(taken)
	}()
	start = time.Now()
	set(true)
	if err := <-freed; err != nil {
		t.Error(err)
	}
	if d := time.Since(start); d < 3*time.Second {
		t.Errorf("on after %v, so the address was not in the way", d)
	}
	works("on again")
	if err := vpn.Remove(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "nothing is left", func() error {
		if _, err := net.InterfaceByName(name); err == nil {
			return errors.New("the adapter is there")
		}
		if out := shell("Get-Service 'NetworkMeshWireGuard*' | Format-Table Name,Status; Get-ChildItem '" + dir + "' -Filter 'nm-own*'"); out != "" {
			return errors.New(out)
		}
		return nil
	})
}
