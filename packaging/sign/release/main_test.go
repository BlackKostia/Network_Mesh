package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"

	"network-mesh/internal/update"
)

func TestSign(t *testing.T) {
	newKey := func() string {
		e, err := openpgp.NewEntity("test", "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		w, err := armor.Encode(&b, openpgp.PrivateKeyType, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.SerializePrivate(w, nil); err != nil {
			t.Fatal(err)
		}
		w.Close()
		return b.String()
	}
	dir := t.TempDir()
	a, b, sig := filepath.Join(dir, "a.deb"), filepath.Join(dir, "b.pkg"), filepath.Join(dir, "x.sig")
	os.WriteFile(a, []byte("a"), 0o600)
	os.WriteFile(b, []byte("b"), 0o600)
	key := newKey()
	k, err := private(key)
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := update.PublicKey(k.Public())
	accepted = func([]byte) error { return errors.New("no") }
	defer func() { accepted = update.Accepted }()
	if sign(key, "1.2.3", sig, []string{a}) == nil {
		t.Error("signed with a key that nobody trusts")
	}
	accepted = func([]byte) error { return nil }
	for _, f := range []string{a, b} { // one after the other, as in release.yml
		if err := sign(key, "1.2.3", sig, []string{f}); err != nil {
			t.Fatal(err)
		}
	}
	text, _ := os.ReadFile(sig)
	if s, err := update.Verify(text, []string{pub}); err != nil || len(s.Sums) != 2 {
		t.Error(s, err)
	}
	if sign(newKey(), "1.2.3", sig, []string{a}) == nil || sign(key, "1.2.4", sig, []string{a}) == nil || sign("", "1.2.3", sig, []string{a}) == nil {
		t.Error("changed a signature of another key or version")
	}
}
