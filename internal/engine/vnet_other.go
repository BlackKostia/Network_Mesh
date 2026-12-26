//go:build !linux && !windows && !darwin

package engine

import (
	"errors"

	"network-mesh/internal/netsetup"
)

type adapter struct{}

func (m *Manager) adapterLocked() (*adapter, error) { return nil, errors.New("not supported") }
func (a *adapter) add(*vroute)                      {}
func (a *adapter) remove(string)                    {}
func (a *adapter) close()                           {}
func (a *adapter) order(netsetup.NamesOrder) bool   { return false }
func (a *adapter) dead() bool                       { return false }
