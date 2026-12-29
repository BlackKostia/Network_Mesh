// Package tsstate keeps the identity of a Tailscale node in a sealed file.
// tsnet's own store writes its keys in plain JSON.
package tsstate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sync"

	"tailscale.com/ipn"

	"network-mesh/internal/vault"
)

const fileName = "tailscaled.state"

// Store is an ipn.StateStore.
type Store struct {
	file *vault.File
	v    *vault.Vault

	mu      sync.Mutex
	cache   map[ipn.StateKey][]byte
	plain   bool // the file of an older version could not be moved yet
	unsaved bool // nothing can hold the key, so this is only in memory
}

func file(v *vault.Vault, dir, id string) *vault.File {
	return v.File(filepath.Join(dir, fileName), "tailscale identity "+id, whole)
}

func whole(b []byte) bool {
	var m map[ipn.StateKey][]byte
	return json.Unmarshal(b, &m) == nil
}

// Open reads the identity of the network id in dir. If there is one that can't
// be opened now, it returns an error of package vault, and the node must not
// start: it would register as another device.
func Open(v *vault.Vault, dir, id string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	vault.Sweep(dir, fileName, vault.SealedName(fileName))
	s := &Store{v: v, file: file(v, dir, id), cache: map[ipn.StateKey][]byte{}}
	b, plain, err := s.file.Read()
	if errors.Is(err, vault.ErrLost) && v.Ready() {
		// The user has chosen to begin with a new key, see vault.Renew.
		if err := s.file.SetAside(); err != nil {
			return nil, err
		}
		b, plain, err = s.file.Read()
	}
	if errors.Is(err, fs.ErrNotExist) {
		s.unsaved = !v.Ready()
		return s, nil
	} else if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.cache); err != nil {
		return nil, fmt.Errorf("%s: %w", fileName, err)
	}
	if s.cache == nil {
		s.cache = map[ipn.StateKey][]byte{}
	}
	s.plain = plain
	return s, nil
}

// ReadState implements ipn.StateStore.
func (s *Store) ReadState(id ipn.StateKey) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.cache[id]
	if !ok {
		return nil, ipn.ErrStateNotExist
	}
	return bytes.Clone(b), nil
}

// WriteState implements ipn.StateStore.
func (s *Store) WriteState(id ipn.StateKey, b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.cache[id]; ok == (b != nil) && bytes.Equal(old, b) {
		return nil
	}
	next := maps.Clone(s.cache)
	if b == nil {
		delete(next, id)
	} else {
		next[id] = bytes.Clone(b)
	}
	old := s.cache
	s.cache = next
	if err := s.saveLocked(); err != nil {
		s.cache = old
		return err
	}
	return nil
}

func (s *Store) saveLocked() error {
	b, err := json.Marshal(s.cache)
	if err != nil {
		return err
	}
	plain, err := s.file.Write(b)
	if err != nil && s.v.Err() != nil {
		s.plain, s.unsaved = false, true
		return nil // it goes on in memory, and the window says so
	}
	if err == nil {
		s.plain, s.unsaved = plain, false
	}
	return err
}

// Settle saves what could not be saved or sealed before. It tells whether the
// identity is still in plain text or only in memory.
func (s *Store) Settle() (plain, unsaved bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.plain && s.v.MayMove() || s.unsaved && s.v.Ready() {
		if len(s.cache) > 0 {
			s.saveLocked()
		} else {
			s.unsaved = false
		}
	}
	return s.plain, s.unsaved && len(s.cache) > 0
}

// Move seals the identity of a network that is not running.
func Move(v *vault.Vault, dir, id string) (plain bool) {
	_, plain, _ = file(v, dir, id).Read()
	return plain
}
