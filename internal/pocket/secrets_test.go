package pocket

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"network-mesh/internal/vault"
)

const secretConf = "[Interface]\nPrivateKey = yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk=\nAddress = 10.9.0.2/32\n[Peer]\nPublicKey = xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg=\nEndpoint = 192.0.2.1:51820\nAllowedIPs = 10.9.0.0/24\n"

// nowhere fails if the text is in any file under dir.
func nowhere(t *testing.T, dir, text string) {
	t.Helper()
	filepath.WalkDir(dir, func(name string, e os.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			if b, _ := os.ReadFile(name); bytes.Contains(b, []byte(text)) {
				t.Errorf("%s has it in plain text", name)
			}
		}
		return nil
	})
}

func open(t *testing.T, dir, id string, key []byte, err error) *Manager {
	t.Helper()
	m, err := New(dir, vault.With(dir, id, key, err))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSecretsMove(t *testing.T) {
	dir := t.TempDir()
	old := map[string]any{"on": false, "nets": []map[string]any{{"id": "aaaaaaaa", "name": "Home", "alias": "home", "kind": "wireguard", "conf": secretConf, "user": "me", "password": "pass-word"}}}
	b, _ := json.Marshal(old)
	for name, text := range map[string]string{"config.json": string(b), "config.json.tmp": string(b), "zerotier/identity.secret": "0123456789:0:pub:zero-secret",
		"networks/aaaaaaaa/tailscaled.state": `{"_machinekey":"bWFjaGluZS1zZWNyZXQ="}`} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700)
		os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600)
	}
	secrets := []string{"yAnz5TF", "pass-word", "zero-secret", "bWFjaGluZS1zZWNyZXQ"}

	// Without a key all stays as it is, and works.
	m := open(t, dir, "locked", nil, vault.ErrLocked)
	if n := m.Config().Nets[0]; n.Conf != secretConf || n.Password != "pass-word" {
		t.Fatalf("%+v", n)
	}
	m.Close()
	if b, _ := os.ReadFile(filepath.Join(dir, "config.json")); !strings.Contains(string(b), "pass-word") {
		t.Fatal("lost without a key")
	}

	for range 2 {
		m = open(t, dir, testID, testKey, nil)
		if n := m.Config().Nets[0]; n.Conf != secretConf || n.User != "me" || n.Password != "pass-word" {
			t.Fatalf("%+v", n)
		}
		if s := m.State().Secrets; s.Kind != "" || s.Unsaved != 0 {
			t.Fatalf("%+v", s)
		}
		m.Close()
		for _, s := range secrets {
			nowhere(t, dir, s)
		}
	}
	s, err := openZTSecret(vault.With(dir, testID, testKey, nil), dir)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := s.Get(); !strings.Contains(string(b), "zero-secret") {
		t.Fatalf("the identity is %q", b)
	}
}

func TestSecretsLost(t *testing.T) {
	dir := t.TempDir()
	m := open(t, dir, testID, testKey, nil)
	id := add(t, m, Net{Name: "Home", Kind: KindWireGuard, Conf: secretConf})
	s, err := openZTSecret(m.vault, dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Put([]byte("zero-secret"))
	m.Close()

	// The phone does not give the key: nothing is overwritten.
	m = open(t, dir, "lost", nil, vault.ErrLost)
	if s := m.State().Secrets; s.Kind != "lost" || !s.Used {
		t.Fatalf("%+v", s)
	}
	if _, err := openZTSecret(m.vault, dir); err == nil {
		t.Fatal("a new identity instead of the closed one")
	}
	call(t, m, "setNet", map[string]any{"id": id, "on": false})
	call(t, m, "setNet", map[string]any{"id": id, "on": true})
	if _, err := m.start(m.Config().Nets[0], ""); err == nil || err.Error() != "secret_gone" && err.Error() != "secret_locked" {
		t.Fatal(err)
	}
	m.Close()
	m = open(t, dir, testID, testKey, nil)
	if n := m.Config().Nets[0]; n.Conf != secretConf {
		t.Fatalf("lost: %+v", n)
	}
	m.Close()

	// The user begins anew.
	m = open(t, dir, "lost", nil, vault.ErrLost)
	defer m.Close()
	if err := m.NewKey("fedcba9876543210", bytes.Repeat([]byte{9}, 32)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.start(m.Config().Nets[0], ""); err == nil || err.Error() != "secret_gone" {
		t.Fatal(err)
	}
	call(t, m, "saveNet", Net{ID: id, Name: "Home", Alias: "home", Kind: KindWireGuard, Conf: secretConf})
	if n := m.Config().Nets[0]; n.Conf != secretConf || n.closed != "" {
		t.Fatalf("%+v", n)
	}
	nowhere(t, dir, "yAnz5TF")
	if s, err := openZTSecret(m.vault, dir); err != nil {
		t.Fatal(err)
	} else if _, ok := s.Get(); ok {
		t.Fatal("an identity out of nowhere")
	}
}

func TestSecretsUnsaved(t *testing.T) {
	dir := t.TempDir()
	m := open(t, dir, "locked", nil, vault.ErrLocked)
	add(t, m, Net{Name: "Home", Kind: KindWireGuard, Conf: secretConf})
	if s := m.State().Secrets; s.Unsaved != 1 || s.Kind != "locked" {
		t.Fatalf("%+v", s)
	}
	nowhere(t, dir, "yAnz5TF")
	m.Close()
}
