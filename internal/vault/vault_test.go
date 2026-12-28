package vault

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type memory struct {
	mu   sync.Mutex
	keys map[string][]byte
	err  error
}

func (m *memory) Name() string { return "memory" }

func (m *memory) Get(id string, _ *Meta, _ bool) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	if k := m.keys[id]; k != nil {
		return k, nil
	}
	return nil, ErrLost
}

func (m *memory) Put(id string, key []byte, _ *Meta, _ bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err == nil {
		m.keys[id] = bytes.Clone(key)
	}
	return m.err
}

func useMemory(t *testing.T) *memory {
	m := &memory{keys: map[string][]byte{}}
	old := Holders
	Holders = func(bool) []Holder { return []Holder{m} }
	t.Cleanup(func() { Holders = old })
	return m
}

func TestSeal(t *testing.T) {
	useMemory(t)
	dir := t.TempDir()
	v := Open(dir, false)
	a, err := v.Seal("router 1", []byte("secret"))
	if err != nil || strings.Contains(a, "secret") {
		t.Fatal(a, err)
	}
	if b, _ := v.Seal("router 1", []byte("secret")); a == b {
		t.Error("the same text twice")
	}
	again := Open(dir, false)
	if b, err := again.Unseal("router 1", a); err != nil || string(b) != "secret" {
		t.Error(b, err)
	}
	if _, err := again.Unseal("router 2", a); err != ErrDamaged {
		t.Error("it opens in another place:", err)
	}
	for _, x := range []string{"", "secret", "v1:", a[:len(a)-8], a[:30], strings.Replace(a, "v1:", "v2:", 1)} {
		if _, err := again.Unseal("router 1", x); err == nil {
			t.Error("opened", x)
		}
	}
	other := Open(t.TempDir(), false)
	if _, err := other.Unseal("router 1", a); err != ErrLost {
		t.Error("another key opens it:", err)
	}
}

// The window and the service start at the same moment.
func TestOneKey(t *testing.T) {
	m := useMemory(t)
	dir := t.TempDir()
	ids := make([]string, 20)
	var all sync.WaitGroup
	for i := range ids {
		all.Go(func() { ids[i] = Open(dir, false).now().id })
	}
	all.Wait()
	for _, id := range ids {
		if id == "" || id != ids[0] {
			t.Error("different keys:", ids)
		}
	}
	if len(m.keys) != 1 {
		t.Error(len(m.keys), "keys")
	}
}

func TestMetaGone(t *testing.T) {
	m := useMemory(t)
	dir := t.TempDir()
	s, _ := Open(dir, false).Seal("x", []byte("secret"))
	os.WriteFile(filepath.Join(dir, "a.sealed.json"), []byte(`{"x":"`+s+`"}`), 0o600)
	for _, damage := range []func(){func() { os.Remove(metaFile(dir)) }, func() { os.WriteFile(metaFile(dir), []byte("{"), 0o600) }} {
		damage()
		if b, err := Open(dir, false).Unseal("x", s); err != nil || string(b) != "secret" {
			t.Error("the key is lost with the file:", err)
		}
	}
	os.Remove(metaFile(dir))
	clear(m.keys)
	if v := Open(dir, false); v.State().Kind != "lost" || len(m.keys) != 0 {
		t.Error("a new key takes the place of the old one")
	}
}

func TestService(t *testing.T) {
	useMemory(t)
	v := Open(t.TempDir(), true)
	if !v.Ready() || v.MayMove() {
		t.Error("the service would seal what it can't open before sign-in")
	}
}

func TestWith(t *testing.T) {
	v := With(t.TempDir(), "0123456789abcdef", bytes.Repeat([]byte{1}, 32), nil)
	s, err := v.Seal("x", []byte("secret"))
	if err != nil || !v.MayMove() {
		t.Fatal(err)
	}
	if b, err := v.Unseal("x", s); err != nil || string(b) != "secret" {
		t.Error(err)
	}
	if v = With(t.TempDir(), "0123456789abcdef", nil, ErrLost); v.Ready() || !errors.Is(v.Err(), ErrLost) || v.State().Kind != "lost" {
		t.Error(v.State())
	}
}

// bootOnly is the place for the time before sign-in, on a system without
// another one.
type bootOnly struct{ *memory }

func (bootOnly) Name() string { return bootName }

func (b bootOnly) Put(id string, key []byte, m *Meta, ask bool) error {
	if !ask {
		return ErrNone
	}
	return b.memory.Put(id, key, m, ask)
}

func TestRenew(t *testing.T) {
	m := useMemory(t)
	dir := t.TempDir()
	sealed, _ := Open(dir, false).Seal("x", []byte("secret"))
	if err := WriteFile(filepath.Join(dir, "a.json"), []byte(sealed)); err != nil {
		t.Fatal(err)
	}
	was, _ := os.ReadFile(metaFile(dir))
	clear(m.keys)
	v := Open(dir, false)
	if s := v.State(); s.Kind != "lost" || !s.Used {
		t.Fatalf("%+v", s)
	}

	m.err = ErrDeclined
	if err := v.Renew(); !errors.Is(err, ErrDeclined) {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(metaFile(dir)); string(now) != string(was) {
		t.Error("a new key that failed has changed the file")
	}
	m.err = nil

	Holders = func(bool) []Holder { return []Holder{bootOnly{m}} }
	v = Open(dir, false)
	if err := v.Renew(); err != nil {
		t.Fatal(err)
	}
	if s := v.State(); s.Kind != "" || !s.Boot {
		t.Errorf("%+v", s)
	}
	if _, err := v.Unseal("x", sealed); !errors.Is(err, ErrLost) {
		t.Error(err)
	}
}
