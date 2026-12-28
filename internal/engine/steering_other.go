//go:build !windows

package engine

import (
	"network-mesh/internal/config"
	"network-mesh/internal/home"
	"network-mesh/internal/netsetup"
)

// steering is only for Windows. Linux gives a program an adapter of its own.
type steering struct{}

func steeredPrograms(config.Config) []netsetup.Program { return nil }

func homeNet(config.Config) *netsetup.Home { return nil }

// Home is only for Windows. Linux shares a VPN without the engine.
func (m *Manager) Home() home.State { return home.State{Devices: []home.Device{}} }

// FreeHome is only for Windows too.
func (m *Manager) FreeHome(bool) {}

func (m *Manager) steerLocked(netsetup.Plan) {}

func (m *Manager) steeredLocked(config.Program, *ProgramState) {}
