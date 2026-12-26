//go:build !windows

package engine

import (
	"network-mesh/internal/config"
	"network-mesh/internal/netsetup"
)

// steering is only for Windows. Linux gives a program an adapter of its own.
type steering struct{}

func steeredPrograms(config.Config) []netsetup.Program { return nil }

func (m *Manager) steerLocked(netsetup.Plan) {}

func (m *Manager) steeredLocked(config.Program, *ProgramState) {}
