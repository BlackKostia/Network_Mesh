// Package vaulttest is a place for keys that tests can lock and lose, so that
// they never touch the one of the system.
package vaulttest

import (
	"sync"

	"network-mesh/internal/vault"
)

// System is a pretended system with a keyring.
type System struct {
	mu   sync.Mutex
	keys map[string][]byte
	err  error
	Asks int // how often the user was asked
}

// Use replaces the place of the system in this test program.
func Use() *System {
	s := &System{keys: map[string][]byte{}}
	vault.Holders = func(bool) []vault.Holder { return []vault.Holder{s} }
	return s
}

// Fail makes every call fail with err, or work again if it is nil. Asking the
// user helps against vault.ErrLocked.
func (s *System) Fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// Lose forgets all keys.
func (s *System) Lose() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.keys)
}

// Keys is how many there are.
func (s *System) Keys() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.keys)
}

func (s *System) blocked(ask bool) error {
	if s.err == vault.ErrLocked && ask {
		s.Asks++
		s.err = nil
	}
	return s.err
}

// Name implements vault.Holder.
func (s *System) Name() string { return "test" }

// Get implements vault.Holder.
func (s *System) Get(id string, _ *vault.Meta, ask bool) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.blocked(ask); err != nil {
		return nil, err
	}
	if k, ok := s.keys[id]; ok {
		return append([]byte{}, k...), nil
	}
	return nil, vault.ErrLost
}

// Put implements vault.Holder.
func (s *System) Put(id string, key []byte, _ *vault.Meta, ask bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.blocked(ask); err != nil {
		return err
	}
	s.keys[id] = append([]byte{}, key...)
	return nil
}
