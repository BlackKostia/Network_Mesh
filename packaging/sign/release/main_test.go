package main

import (
	"bytes"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"

	"network-mesh/internal/update"
)

func newKey(t *testing.T) string {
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

// Installed apps take no update with another certificate.
func TestCertificate(t *testing.T) {
	key := newKey(t)
	a, _, err := certificate(key)
	if err != nil {
		t.Fatal(err)
	}
	b, _, _ := certificate(key)
	if !bytes.Equal(a, b) {
		t.Error("two different certificates for one key")
	}
	c, err := x509.ParseCertificate(a)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(c.Subject, c.SerialNumber, c.NotBefore, c.NotAfter, c.SignatureAlgorithm, len(c.Extensions)); got != "CN=Network_Mesh 1 2026-01-01 00:00:00 +0000 UTC 2076-01-01 00:00:00 +0000 UTC SHA256-RSA 0" {
		t.Error("the certificate has changed:", got)
	}
}

func TestSign(t *testing.T) {
	dir := t.TempDir()
	a, b, sig := filepath.Join(dir, "a.deb"), filepath.Join(dir, "b.pkg"), filepath.Join(dir, "x.sig")
	os.WriteFile(a, []byte("a"), 0o600)
	os.WriteFile(b, []byte("b"), 0o600)
	key := newKey(t)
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
	if sign(newKey(t), "1.2.3", sig, []string{a}) == nil || sign(key, "1.2.4", sig, []string{a}) == nil || sign("", "1.2.3", sig, []string{a}) == nil {
		t.Error("changed a signature of another key or version")
	}
}
