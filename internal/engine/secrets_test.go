package engine

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"tailscale.com/ipn"

	"network-mesh/internal/config"
	"network-mesh/internal/router"
	"network-mesh/internal/vault"
	"network-mesh/internal/vault/tsstate"
	"network-mesh/internal/vault/vaulttest"
)

// No test may put a key into the keyring of whoever runs it.
var keys = vaulttest.Use()

const (
	oldPassword = "router-pass-1"
	oldToken    = "computer-token-2"
	oldNode     = "node-private-key-3"
	oldInvite   = "INVITATIONTOKEN444444444444"
)

// oldData writes a data directory as version 0.28.0 did.
func oldData(t *testing.T) string {
	dir := t.TempDir()
	put := func(name string, v any) {
		t.Helper()
		b, err := json.Marshal(v)
		if err == nil {
			os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700)
			err = os.WriteFile(filepath.Join(dir, name), b, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	type m = map[string]any
	put("routers.json", []m{{"id": "r1", "name": "Home", "net": "if:wlan0", "mac": "02:00:00:00:00:01", "login": m{"kind": "tplink", "host": "192.168.1.1", "password": oldPassword},
		"group": m{"on": true, "from": "22:00", "to": "07:00", "days": []int{0, 1}, "devices": []string{kid}}, "known": m{}, "pauses": m{kid: "0001-01-01T00:00:00Z"}, "skips": m{}, "applied": m{}}})
	put("computers.json", m{"share": "p1", "trusted": []m{{"id": "t1", "name": "T", "net": "p1", "node": "n1", "hash": hashOf("x")}},
		"computers": []m{{"id": "c1", "name": "C", "net": "p1", "node": "n2", "token": oldToken}}})
	put("networks/p1/tailscaled.state", map[string][]byte{"_machinekey": []byte(oldNode)})
	put("networks.saved-2026-12-01-101010/p9/tailscaled.state", map[string][]byte{"_machinekey": []byte(oldNode)})
	c := config.Default()
	c.Settings.ProxyEnabled = false
	c.Profiles = []config.Profile{{ID: "p1", Name: "Work", Alias: "work", Hostname: "h"}}
	c.Invites = []config.Invite{{ID: "i1", Name: "G", Token: oldInvite, Kind: config.InviteTCP, Net: "p1", Host: "nas", Port: 22, Via: "p1", ListenPort: 20000, Expires: time.Now().Add(time.Hour)}}
	if err := config.Save(dir, c); err != nil {
		t.Fatal(err)
	}
	put("config.broken-2026-12-01-101010.json", m{"invites": []m{{"id": "old", "token": oldInvite}}, "bridges": "x"})
	put("computers.broken.json", m{"token": oldToken})
	put(".routers.json-123.tmp", m{"password": oldPassword})
	return dir
}

// plainSecrets lists files with a secret of oldData in them.
func plainSecrets(t *testing.T, dir string) (out []string) {
	node, _ := json.Marshal([]byte(oldNode)) // the store writes base64
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Error(err)
		}
		if err == nil && d.Type().IsRegular() {
			b, _ := os.ReadFile(path)
			for _, s := range []string{oldPassword, oldToken, strings.Trim(string(node), `"`), oldNode, oldInvite} {
				if strings.Contains(string(b), s) {
					rel, _ := filepath.Rel(dir, path)
					out = append(out, rel)
					break
				}
			}
		}
		return nil
	})
	return out
}

func identity(t *testing.T, v *vault.Vault, dir string) string {
	t.Helper()
	s, err := tsstate.Open(v, profileDir(dir, "p1"), "p1")
	if err != nil {
		return err.Error()
	}
	b, _ := s.ReadState(ipn.MachineKeyStateKey)
	return string(b)
}

// checkAll says what of oldData a manager still knows.
func checkAll(t *testing.T, m *Manager) {
	t.Helper()
	m.routers.mu.Lock()
	if len(m.routers.saved) != 1 {
		t.Error("routers:", len(m.routers.saved))
	} else if s := m.routers.saved[0]; s.openLocked(m.secrets.vault) != nil || s.Login.Password != oldPassword || !s.Group.On || len(s.Pauses) != 1 {
		t.Errorf("the router: %+v", s)
	}
	m.routers.mu.Unlock()
	if c, err := m.computer("c1"); err != nil || c.Token != oldToken {
		t.Error("the computer:", c, err)
	}
	if len(m.comp.saved.Trusted) != 1 {
		t.Error("the trusted computer is gone")
	}
	if l := m.Config().Invites; len(l) != 1 || l[0].Token != oldInvite {
		t.Error("the invitation:", l)
	}
	if got := identity(t, m.secrets.vault, m.dir); got != oldNode {
		t.Error("the identity:", got)
	}
}

func TestMoveSecrets(t *testing.T) {
	keys.Fail(nil)
	dir := oldData(t)
	if n := len(plainSecrets(t, dir)); n != 9 {
		t.Fatal("the test has other data:", plainSecrets(t, dir))
	}
	for range 2 {
		m, err := New(dir)
		if err != nil {
			t.Fatal(err)
		}
		if s := m.State().Secrets; s.Kind != "" || s.Open+s.Unsaved != 0 {
			t.Errorf("%+v", s)
		}
		checkAll(t, m)
		m.Close()
		if l := plainSecrets(t, dir); len(l) != 0 {
			t.Error("still in plain text:", l)
		}
	}
	// Version 0.28.0 must be able to start here.
	if c, err := config.Load(dir); err != nil || len(c.Invites) != 0 {
		t.Error(err, c.Invites)
	}
}

// Nothing holds the key: all goes on as before, and the window says so.
func TestSecretsWithoutKey(t *testing.T) {
	defer keys.Fail(nil)
	for _, fail := range []error{vault.ErrNone, vault.ErrLocked, errors.New("broken")} {
		keys.Fail(fail)
		dir := oldData(t)
		m, err := New(dir)
		if err != nil {
			t.Fatal(err)
		}
		if s := m.State().Secrets; s.Kind == "" || s.Open != 4 {
			t.Errorf("%v: %+v", fail, s)
		}
		checkAll(t, m)
		// A new secret is not written.
		m.comp.mu.Lock()
		m.comp.saved.Computers = append(m.comp.saved.Computers, Computer{ID: "c2", Name: "D", Net: "p1", Node: "n3", Token: "new-token", Secret: vault.NewText("new-token")})
		err = m.comp.save(dir)
		m.comp.mu.Unlock()
		b, _ := os.ReadFile(plainFile(dir, "computers"))
		if err != nil || strings.Contains(string(b), "new-token") || !strings.Contains(string(b), oldToken) {
			t.Errorf("%v %s", err, b)
		}
		m.settleSecrets()
		if s := m.State().Secrets; s.Unsaved != 1 {
			t.Errorf("%+v", s)
		}
		// The user unlocks the keyring.
		keys.Fail(nil)
		if err := m.secrets.vault.Unlock(); err != nil {
			t.Error(err)
		}
		m.LookForKey()
		if s := m.State().Secrets; s.Kind != "" || s.Open+s.Unsaved != 0 {
			t.Errorf("%+v", s)
		}
		if l := plainSecrets(t, dir); len(l) != 0 {
			t.Error("still in plain text:", l)
		}
		checkAllBut(t, m, "c2")
		m.Close()
	}
}

func checkAllBut(t *testing.T, m *Manager, extra string) {
	t.Helper()
	if c, err := m.computer(extra); err != nil || c.Token != "new-token" {
		t.Error("the new one:", c, err)
	}
	m.comp.mu.Lock()
	m.comp.saved.Computers = slices.DeleteFunc(m.comp.saved.Computers, func(c Computer) bool { return c.ID == extra })
	m.comp.mu.Unlock()
	checkAll(t, m)
}

// The keyring is locked at a later start: nothing is lost, nothing goes back
// to plain text, and no network registers anew.
func TestSecretsLocked(t *testing.T) {
	keys.Fail(nil)
	defer keys.Fail(nil)
	dir := oldData(t)
	m, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	m.Close()
	before, _ := os.ReadFile(vault.SealedName(filepath.Join(profileDir(dir, "p1"), "tailscaled.state")))

	keys.Fail(vault.ErrLocked)
	if m, err = New(dir); err != nil {
		t.Fatal(err)
	}
	if s := m.State().Secrets; s.Kind != "locked" {
		t.Errorf("%+v", s)
	}
	if err := m.Update(func(c *config.Config) error { c.Profiles[0].Enabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the network says what is wrong", func() error {
		if c := m.conn("p1"); c == nil || !c.waitsForKey() {
			return errors.New("it does not")
		}
		return nil
	})
	if _, err := m.computer("c1"); code(err) != "secret_locked" {
		t.Error(err)
	}
	m.routers.mu.Lock()
	if err := m.routers.saved[0].openLocked(m.secrets.vault); code(err) != "secret_locked" {
		t.Error(err)
	}
	err = m.saveRoutersLocked() // as a change of a pause does
	m.routers.mu.Unlock()
	if err != nil {
		t.Error(err)
	}
	m.Update(func(c *config.Config) error { c.Profiles[0].Enabled = false; return nil })
	after, _ := os.ReadFile(vault.SealedName(filepath.Join(profileDir(dir, "p1"), "tailscaled.state")))
	if string(after) != string(before) || len(after) == 0 {
		t.Error("the identity was changed")
	}
	if l := plainSecrets(t, dir); len(l) != 0 {
		t.Error("again in plain text:", l)
	}
	keys.Fail(nil)
	m.secrets.vault.Unlock()
	m.LookForKey()
	eventually(t, "the network has stopped", func() error {
		if m.conn("p1") != nil {
			return errors.New("it has not")
		}
		return nil
	})
	checkAll(t, m)
	m.Close()
}

// The folder came from another computer, or the keyring was deleted.
func TestSecretsLost(t *testing.T) {
	keys.Fail(nil)
	dir := oldData(t)
	m, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	m.Close()
	keys.Lose()
	if m, err = New(dir); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if s := m.State().Secrets; s.Kind != "lost" || keys.Keys() != 0 {
		t.Errorf("%+v, %d keys", s, keys.Keys())
	}
	if _, err := m.computer("c1"); code(err) != "secret_gone" {
		t.Error(err)
	}
	if got := identity(t, m.secrets.vault, dir); got != vault.ErrLost.Error() {
		t.Error("the identity:", got)
	}
	if err := m.secrets.vault.Renew(); err != nil {
		t.Fatal(err)
	}
	m.LookForKey()
	if s := m.State().Secrets; s.Kind != "" {
		t.Errorf("%+v", s)
	}
	if got := identity(t, m.secrets.vault, dir); got != "" {
		t.Error("the identity:", got)
	}
	// The old one is still there under another name.
	if l, _ := filepath.Glob(filepath.Join(profileDir(dir, "p1"), "tailscaled.state.sealed-*")); len(l) != 1 {
		t.Error(l)
	}
	m.routers.mu.Lock()
	defer m.routers.mu.Unlock()
	if s := m.routers.saved[0]; code(s.openLocked(m.secrets.vault)) != "secret_gone" || !s.Group.On {
		t.Error("the router lost more than its password")
	}
}

// The program ends after the sealed file is there and before the plain one is
// gone, in every file.
func TestMoveInterrupted(t *testing.T) {
	keys.Fail(nil)
	dir := oldData(t)
	copies := map[string][]byte{}
	names := []string{"routers.json", "computers.json", "config.json", "networks/p1/tailscaled.state"}
	for _, n := range names {
		copies[n], _ = os.ReadFile(filepath.Join(dir, n))
	}
	m, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	m.Close()
	for i := range 1 << len(names) {
		back := func() {
			for k, n := range names {
				if i>>k&1 == 1 {
					os.WriteFile(filepath.Join(dir, n), copies[n], 0o600)
				}
			}
		}
		back()
		if m, err = New(dir); err != nil {
			t.Fatal(err)
		}
		checkAll(t, m)
		m.Close()
		if l := plainSecrets(t, dir); len(l) != 0 {
			t.Error("still in plain text:", i, l)
		}
	}
	// A power cut has taken the key with it: the plain files count.
	for _, n := range names {
		os.WriteFile(filepath.Join(dir, n), copies[n], 0o600)
		early := time.Now().Add(-time.Hour)
		os.Chtimes(filepath.Join(dir, n), early, early)
	}
	keys.Lose()
	if m, err = New(dir); err != nil {
		t.Fatal(err)
	}
	checkAll(t, m)
	if err := m.secrets.vault.Renew(); err != nil {
		t.Error(err)
	}
	m.LookForKey()
	checkAll(t, m)
	if l := plainSecrets(t, dir); len(l) != 0 {
		t.Error("still in plain text:", l)
	}
	m.Close()
}

// An older version has run after the move and began with nothing.
func TestOlderVersionBetween(t *testing.T) {
	keys.Fail(nil)
	dir := oldData(t)
	m, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	m.Close()
	later := time.Now().Add(time.Minute)
	b, _ := json.Marshal([]map[string]any{{"id": "r2", "mac": "02:00:00:00:00:02", "login": router.Login{Kind: "asus", Host: "192.168.2.1", Password: "second"}}})
	os.WriteFile(filepath.Join(dir, "routers.json"), b, 0o600)
	b, _ = json.Marshal(map[string][]byte{"_machinekey": []byte("newer")})
	state := filepath.Join(profileDir(dir, "p1"), "tailscaled.state")
	os.WriteFile(state, b, 0o600)
	os.Chtimes(state, later, later)
	if m, err = New(dir); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if got := identity(t, m.secrets.vault, dir); got != "newer" {
		t.Error("the identity:", got)
	}
	m.routers.mu.Lock()
	defer m.routers.mu.Unlock()
	if len(m.routers.saved) != 2 || m.routers.saved[0].Login.Password != oldPassword && m.routers.saved[0].openLocked(m.secrets.vault) != nil || m.routers.saved[1].Login.Password != "second" {
		t.Errorf("%+v", m.routers.saved)
	}
	if _, err := os.Stat(state); err == nil {
		t.Error("the plain file is still there")
	}
}
