//go:build !linux && !windows && !darwin

package engine

import "errors"

type adapter struct{}

func (m *Manager) adapterLocked() (*adapter, error) { return nil, errors.New("not supported") }
func (a *adapter) add(*vroute)                      {}
func (a *adapter) remove(string)                    {}
func (a *adapter) close()                           {}
func (a *adapter) dead() bool                       { return false }
