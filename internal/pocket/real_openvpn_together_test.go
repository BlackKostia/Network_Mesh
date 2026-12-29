//go:build linux || windows

package pocket

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/vpn"
)

// TestRealOpenVPNTogether has two OpenVPN servers give this computer the same
// address and the whole internet.
func TestRealOpenVPNTogether(t *testing.T) {
	exe := os.Getenv("NM_REAL_EXE")
	if os.Getenv("NM_REAL_OPENVPN") == "" {
		t.Skip("NM_REAL_OPENVPN is not set")
	}
	programFor(exe)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "login.txt"), []byte("kostia\nsecret word\n"), 0o600)
	ids := map[string]string{}
	names := []string{"nm-one", "nm-two"}
	for _, name := range names {
		u, text := newOpenVPN(t, nil, name+".example")
		host(t, u, "10.8.0.1", name, "")
		host(t, u, "198.18.7.7", name, "") // on the internet
		file := filepath.Join(dir, name+".ovpn")
		text = strings.Replace(text, "auth-user-pass", "auth-user-pass login.txt\nredirect-gateway def1", 1)
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		id, err := vpn.Import(file)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { vpn.Remove(id) })
		loginFor(t, id)
		ids[name] = id
	}
	find := func(name string) vpn.VPN {
		for _, v := range vpn.Find(nil).VPNs {
			if v.ID == ids[name] {
				return v
			}
		}
		return vpn.VPN{}
	}
	// up reports whether a connection got its adapter.
	up := func(name string) bool {
		t.Helper()
		if err := vpn.Set(exe, ids[name], true); err != nil {
			t.Logf("%s: %v", name, err)
			return false
		}
		for range 60 {
			if v := find(name); v.On && len(v.Devs) == 1 {
				return true
			}
			time.Sleep(500 * time.Millisecond)
		}
		return false
	}
	talkVia := func(name, addr string) string {
		v := find(name)
		if len(v.Devs) != 1 {
			return "no adapter"
		}
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		defer cancel()
		i, err := net.InterfaceByName(v.Devs[0])
		if err != nil {
			return err.Error()
		}
		d := net.Dialer{Control: func(_, _ string, rc syscall.RawConn) (err error) {
			rc.Control(func(fd uintptr) { err = bindTo(fd, netip.MustParseAddrPort(addr).Addr().Is4(), i) })
			return err
		}}
		c, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return err.Error()
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		fmt.Fprintln(c, "hi")
		s, err := bufio.NewReader(c).ReadString('\n')
		if err != nil {
			return err.Error()
		}
		return strings.TrimSpace(s)
	}
	expect := func(when, whole string) {
		t.Helper()
		for _, addr := range []string{"10.8.0.1:80", "198.18.7.7:80"} {
			for _, name := range append([]string{""}, names...) {
				if name == "" && addr == "10.8.0.1:80" {
					continue // both lead there, and the window asks which one is meant
				}
				var got string
				for range 8 {
					if name != "" {
						got = talkVia(name, addr)
					} else if s, err := talkTo(addr); err != nil {
						got = err.Error()
					} else {
						got = strings.TrimSpace(s)
					}
					if got == map[bool]string{true: whole, false: name}[name == ""]+" hi" {
						break
					}
					time.Sleep(time.Second)
				}
				if want := map[bool]string{true: whole, false: name}[name == ""] + " hi"; got != want {
					t.Errorf("%s, through %q to %s: %q, want %q", when, name, addr, got, want)
				} else {
					t.Logf("%s, through %q to %s: %s", when, name, addr, got)
				}
			}
		}
	}
	defer func() {
		if t.Failed() {
			t.Log(stateOf(names, find))
		}
	}()
	if !up("nm-one") {
		t.Fatal("the first one is not on")
	}
	if err := vpn.SetOnly(exe, ids["nm-two"], true); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		// The address can be there only once, and OpenVPN has no cell.
		var e *config.Error
		if err := vpn.Set(exe, ids["nm-two"], true); !errors.As(err, &e) || e.Code != "vpn_same_address" {
			t.Errorf("the second one: %v", err)
		}
		if s, err := talkTo("198.18.7.7:80"); err != nil || strings.TrimSpace(s) != "nm-one hi" {
			t.Errorf("the first one goes on: %q, %v", s, err)
		}
		return
	}
	if !up("nm-two") {
		t.Fatalf("the second one is not on (%s)", runtime.GOOS)
	}
	expect("two for programs", "nm-one")
	if err := vpn.SetOnly(exe, ids["nm-one"], true); err != nil {
		t.Fatal(err)
	}
	if err := vpn.SetOnly(exe, ids["nm-two"], false); err != nil {
		t.Fatal(err)
	}
	expect("one for programs", "nm-two")
	if err := vpn.Set(exe, ids["nm-two"], false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	if got := talkVia("nm-one", "198.18.7.7:80"); got != "nm-one hi" {
		t.Errorf("the other one is off: %q", got)
	}
}

func talkTo(addr string) (string, error) {
	c, err := net.DialTimeout("tcp", addr, 4*time.Second)
	if err != nil {
		return "", err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	fmt.Fprintln(c, "hi")
	return bufio.NewReader(c).ReadString('\n')
}
