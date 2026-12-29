package vpn

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io/fs"
	"log"
	"path/filepath"
	"strings"
	"sync"

	"network-mesh/internal/config"
	"network-mesh/internal/vault"
)

// The key of a WireGuard connection that is not there yet. Its public part has
// to reach the other side first, which may take days, so the private one waits
// in a sealed file. A backup does not contain it.
func keyFile(v *vault.Vault, dir string) *vault.File {
	return v.File(filepath.Join(dir, "wireguard-key"), "waiting key of WireGuard", func(b []byte) bool { return publicOf(strings.TrimSpace(string(b))) != "" })
}

// MoveKey seals a waiting key of an older version. It reports whether it is
// still in plain text.
func MoveKey(v *vault.Vault, dir string) (plain bool) {
	keyLock.Lock()
	defer keyLock.Unlock()
	_, plain, _ = keyFile(v, dir).Read()
	return plain
}

var keyLock sync.Mutex

// NewKey returns the public part of the waiting key and makes a pair if there
// is none, or if a fresh one is wanted.
func NewKey(v *vault.Vault, dir string, fresh bool) (string, error) {
	keyLock.Lock()
	defer keyLock.Unlock()
	var old error
	if !fresh {
		_, public, err := waitingKey(v, dir)
		if err == nil {
			return public, nil
		} else if errors.Is(err, vault.ErrLocked) || errors.Is(err, vault.ErrNone) || errors.Is(err, vault.ErrDeclined) {
			return "", &config.Error{Code: "secret_locked"}
		} else if vault.Gone(err) {
			// Another key would not suit the other side, so the user has to ask
			// for a fresh one.
			return "", &config.Error{Code: "vpn_key_gone"}
		} else if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errKey) {
			return "", err
		}
		old = err
	}
	if !v.Ready() {
		return "", &config.Error{Code: "secret_unsaved"} // it would be lost with the end of the program
	}
	b := make([]byte, 32)
	rand.Read(b) // never fails
	// The form that WireGuard's own tools give a key.
	b[0] &= 248
	b[31] = b[31]&127 | 64
	f := keyFile(v, dir)
	if fresh || errors.Is(old, errKey) {
		if err := f.Remove(); err != nil {
			return "", err
		}
	}
	if _, err := f.Write([]byte(base64.StdEncoding.EncodeToString(b))); err != nil {
		return "", err
	}
	_, public, err := waitingKey(v, dir)
	return public, err
}

var errKey = errors.New("the file of the key is damaged")

func waitingKey(v *vault.Vault, dir string) (private, public string, err error) {
	text, _, err := keyFile(v, dir).Read()
	if err != nil {
		return "", "", err
	}
	private = strings.TrimSpace(string(text))
	if public = publicOf(private); public == "" {
		return "", "", errKey
	}
	return private, public, nil
}

// publicOf returns the public part of a private key, or nothing if it is none.
func publicOf(private string) string {
	b, err := base64.StdEncoding.DecodeString(private)
	if err != nil {
		return ""
	}
	key, err := ecdh.X25519().NewPrivateKey(b)
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())
}

// UseKey hands settings without a private key to add, with the waiting key in
// them. It must be the one that belongs to public. Once the connection is
// there, the key does not wait any more, so no second connection gets it.
func UseKey(v *vault.Vault, dir, public, text string, add func(string) error) error {
	keyLock.Lock()
	defer keyLock.Unlock()
	private, now, err := waitingKey(v, dir)
	before, after, ok := strings.Cut(text, "[Interface]\n")
	if err != nil || now != public || !ok {
		return &config.Error{Code: "vpn_key_gone"}
	}
	if err := add(before + "[Interface]\nPrivateKey = " + private + "\n" + after); err != nil {
		return err
	}
	if err := keyFile(v, dir).Remove(); err != nil {
		log.Printf("the used key of WireGuard could not be deleted: %v", err)
	}
	return nil
}
