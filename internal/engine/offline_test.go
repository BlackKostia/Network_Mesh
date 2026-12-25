package engine

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"network-mesh/internal/config"
)

// cable leads to a control server until it is cut.
func cable(t *testing.T, url string) (string, func()) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	conns := []net.Conn{}
	cut := func() {
		mu.Lock()
		defer mu.Unlock()
		ln.Close()
		for _, c := range conns {
			c.Close()
		}
	}
	t.Cleanup(cut)
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", strings.TrimPrefix(url, "http://"))
			if err != nil {
				in.Close()
				continue
			}
			mu.Lock()
			conns = append(conns, in, out)
			mu.Unlock()
			go io.Copy(in, out)
			go io.Copy(out, in)
		}
	}()
	return "http://" + ln.Addr().String(), cut
}

func TestOffline(t *testing.T) {
	l := newLab(t)
	url, cut := cable(t, l.home.url)
	l.home.url = url
	m := newManager(t, l, t.TempDir())
	waitOn(t, m, 2, "w", "h")
	offline := func(id string) bool {
		for _, p := range m.State().Profiles {
			if p.ID == id {
				return p.State == "on" && p.Offline
			}
		}
		return false
	}
	if offline("w") || offline("h") {
		t.Error("offline at once")
	}
	cut()
	eventually(t, "the loss of the server shows", func() error {
		if !offline("h") {
			return errors.New("not offline")
		}
		return nil
	})
	if offline("w") {
		t.Error("the other network is offline too")
	}
}

// A sign-in that cannot be read is an error with a way out, and it does not
// touch the other network.
func TestBrokenSignIn(t *testing.T) {
	l := newLab(t)
	dir := t.TempDir()
	m := newManager(t, l, dir)
	waitOn(t, m, 2, "w", "h")
	m.Close()
	if err := os.WriteFile(filepath.Join(profileDir(dir, "h"), "tailscaled.state"), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	waitOn(t, m, 2, "w")
	state := func() string { return m.State().Profiles[1].State }
	eventually(t, "the error shows", func() error {
		if state() != "error" {
			return fmt.Errorf("it is %s", state())
		}
		return nil
	})
	if err := m.Logout(t.Context(), "h"); err != nil {
		t.Fatal(err)
	}
	update(t, m, func(c *config.Config) { c.Profiles[1].Enabled = true })
	waitOn(t, m, 2, "h")
}
