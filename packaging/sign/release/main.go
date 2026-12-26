// Release signs the files of a new version in release.yml, with the key of the
// apt and dnf repositories.
//
//	release sign VERSION SIG FILE...  sign files with $SIGNING_KEY; if SIG is
//	                                  there already, what it says stays in it
//	release public KEY.asc            print a public key for internal/update
//	release android DIR               write key.pk8 and cert.pem for apksigner,
//	                                  from $SIGNING_KEY
package main

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/ProtonMail/go-crypto/openpgp"

	"network-mesh/internal/update"
)

// Tests replace it.
var accepted = update.Accepted

func main() {
	var err error
	switch a := os.Args[1:]; {
	case len(a) == 2 && a[0] == "public":
		var b []byte
		if b, err = os.ReadFile(a[1]); err == nil {
			err = printPublic(string(b))
		}
	case len(a) == 2 && a[0] == "android":
		err = android(os.Getenv("SIGNING_KEY"), a[1])
	case len(a) > 3 && a[0] == "sign":
		err = sign(os.Getenv("SIGNING_KEY"), a[1], a[2], a[3:])
	default:
		err = errors.New("see the comment in main.go")
	}
	if err != nil {
		log.Fatal(err)
	}
}

func entity(armored string) (*openpgp.Entity, error) {
	l, err := openpgp.ReadArmoredKeyRing(strings.NewReader(armored))
	if err != nil {
		return nil, fmt.Errorf("the key: %w", err)
	}
	if len(l) != 1 {
		return nil, fmt.Errorf("%d keys instead of one", len(l))
	}
	return l[0], nil
}

func printPublic(armored string) error {
	e, err := entity(armored)
	if err != nil {
		return err
	}
	k, ok := e.PrimaryKey.PublicKey.(*rsa.PublicKey)
	if !ok {
		return errors.New("not an RSA key")
	}
	s, err := update.PublicKey(k)
	if err != nil {
		return err
	}
	fmt.Printf("%X\n%s\n", e.PrimaryKey.Fingerprint, s)
	return nil
}

func private(armored string) (crypto.Signer, error) {
	if armored == "" {
		return nil, errors.New("the secret SIGNING_KEY is missing, see packaging/PUBLISHING.md")
	}
	e, err := entity(armored)
	if err != nil {
		return nil, err
	}
	if e.PrivateKey == nil || e.PrivateKey.Encrypted {
		return nil, errors.New("SIGNING_KEY is not a secret key without a password")
	}
	k, ok := e.PrivateKey.PrivateKey.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("SIGNING_KEY is not an RSA key")
	}
	return k, nil
}

func sign(armored, version, out string, files []string) error {
	key, err := private(armored)
	if err != nil {
		return err
	}
	pub, err := update.PublicKey(key.Public())
	if err != nil {
		return err
	}
	s := update.Signed{Version: version, Sums: map[string]string{}}
	if b, err := os.ReadFile(out); err == nil {
		old, err := update.Verify(b, []string{pub})
		if err != nil {
			return fmt.Errorf("%s: %w", out, err)
		}
		if old.Version != version {
			return fmt.Errorf("%s is for version %s", out, old.Version)
		}
		s = old
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		s.Sums[filepath.Base(f)] = "sha256:" + hex.EncodeToString(sum[:])
	}
	b, err := s.Sign(key)
	if err != nil {
		return err
	}
	if err := accepted(b); err != nil {
		return errors.New("installed copies do not know this key: SIGNING_KEY is not the one in internal/update/sign.go")
	}
	return os.WriteFile(out, b, 0o644)
}
