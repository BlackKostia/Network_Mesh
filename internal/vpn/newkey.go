package vpn

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"network-mesh/internal/config"
)

// The key of a WireGuard connection that is not there yet. Its public part has
// to reach the other side first, which may take days, so the private one waits
// in a file that only the user can read. A backup does not contain it.
func keyFile(dir string) string { return filepath.Join(dir, "wireguard-key") }

var keyLock sync.Mutex

// NewKey returns the public part of the waiting key and makes a pair if there
// is none, or if a fresh one is wanted.
func NewKey(dir string, fresh bool) (string, error) {
	keyLock.Lock()
	defer keyLock.Unlock()
	if !fresh {
		if _, public, err := waitingKey(dir); err == nil {
			return public, nil
		} else if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errKey) {
			return "", err
		}
	}
	b := make([]byte, 32)
	rand.Read(b) // never fails
	// The form that WireGuard's own tools give a key.
	b[0] &= 248
	b[31] = b[31]&127 | 64
	if err := config.WriteFile(keyFile(dir), []byte(base64.StdEncoding.EncodeToString(b))); err != nil {
		return "", err
	}
	_, public, err := waitingKey(dir)
	return public, err
}

var errKey = errors.New("the file of the key is damaged")

func waitingKey(dir string) (private, public string, err error) {
	text, err := os.ReadFile(keyFile(dir))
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
func UseKey(dir, public, text string, add func(string) error) error {
	keyLock.Lock()
	defer keyLock.Unlock()
	private, now, err := waitingKey(dir)
	before, after, ok := strings.Cut(text, "[Interface]\n")
	if err != nil || now != public || !ok {
		return &config.Error{Code: "vpn_key_gone"}
	}
	if err := add(before + "[Interface]\nPrivateKey = " + private + "\n" + after); err != nil {
		return err
	}
	if os.Remove(keyFile(dir)) != nil {
		// Something holds the file. An empty one makes NewKey start afresh.
		if err := config.WriteFile(keyFile(dir), nil); err != nil {
			log.Printf("the used key of WireGuard could not be deleted: %v", err)
		}
	}
	return nil
}
