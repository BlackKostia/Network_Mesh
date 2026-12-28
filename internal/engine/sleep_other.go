//go:build !windows && !linux

package engine

// watchSleep is for the systems that share a VPN with devices at home.
func (m *Manager) watchSleep() {}
