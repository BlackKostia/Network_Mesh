//go:build !windows

package engine

import (
	"net/netip"
	"os/exec"
	"slices"
	"strings"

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

// sharedHome is the same as Home, but on every system.
func (m *Manager) sharedHome() home.State { return home.Get() }

// homeEnds reports whether nobody will take the devices once the program has
// ended. A service does that, so only the end of the system matters.
func homeEnds() bool {
	out, _ := exec.Command("systemctl", "is-system-running").Output()
	return strings.TrimSpace(string(out)) == "stopping"
}

// FreeHome is only for Windows too.
func (m *Manager) FreeHome(bool) {}

func (m *Manager) steerLocked(netsetup.Plan) {}

func (m *Manager) steeredLocked(config.Program, *ProgramState) {}

func (m *Manager) hear() {}

func (m *Manager) copyFrom([]netip.Addr) {}

// homeListens is a sign of life for the service, which reads only for a program
// that is there.
func homeListens() { home.Listens() }

// homeNames are what the service has read.
func homeNames() []home.Name { return home.Names() }

func hearing(st home.State, devices []VisitDevice) bool {
	return !slices.ContainsFunc(devices, func(d VisitDevice) bool { return !slices.Contains(st.Names, d.MAC) })
}

func hardwareOf(ip netip.Addr, near map[netip.Addr]neighbor) string {
	if x, ok := near[ip]; ok && x.mac != [6]byte{} {
		return x.hardware()
	}
	return ""
}
