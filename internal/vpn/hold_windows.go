package vpn

import (
	"errors"
	"log"
	"path/filepath"
	"runtime"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"golang.zx2c4.com/wireguard/windows/driver"
)

// WireGuard's driver (1.1 and before) can stop Windows with a blue screen when
// it is unloaded: it stands between every program and what Windows knows about
// networks, and a question that is on its way through it then has nowhere to go.
// Windows unloads the driver with its last adapter. So a service keeps one more
// adapter, which is off and has no address, from the first tunnel on until
// Windows shuts down.

const (
	holdService = "NetworkMeshDriver"
	holdAdapter = "Network_Mesh driver"
)

// The same one each time, or Windows would remember a new network with each.
var holdGUID = windows.GUID{Data1: 0x6e6d6472, Data2: 0x6976, Data3: 0x4572, Data4: [8]byte{0x9a, 0x1c, 0x4e, 0x57, 0x4d, 0x48, 0x4c, 0x44}}

// keepDriver starts that service, unless it runs. Without it everything works
// too, so nothing waits for a repair here.
func keepDriver() {
	if _, on := state(holdService); on {
		return
	}
	exe, err := installed()
	if err != nil {
		return
	}
	if !exists(filepath.Join(filepath.Dir(exe), "wireguard.dll")) {
		return
	}
	if err := startHold(exe); err != nil {
		log.Printf("the driver may be unloaded: %v", err)
	}
}

func startHold(exe string) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(holdService)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		s, err = m.CreateService(holdService, exe, mgr.Config{
			DisplayName:  "Network_Mesh WireGuard driver",
			Description:  "Keeps the driver of WireGuard loaded, because Windows can crash when it is unloaded",
			StartType:    mgr.StartManual,
			ErrorControl: mgr.ErrorNormal,
		}, "vpnservice", "driver")
	}
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return err
	}
	for range 80 {
		st, err := s.Query()
		if err != nil {
			return err
		}
		switch st.State {
		case svc.Running:
			return nil
		case svc.Stopped:
			return windows.Errno(st.Win32ExitCode)
		}
		time.Sleep(250 * time.Millisecond)
	}
	return windows.ERROR_TIMEOUT
}

// keepDriverOf starts the service once a tunnel runs. Before that, both would
// install the driver at the same time.
func keepDriverOf(service string) {
	for range 240 {
		if running(service) {
			keepDriver()
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func running(service string) bool {
	m, err := mgr.Connect()
	if err != nil {
		return false
	}
	defer m.Disconnect()
	s, err := m.OpenService(service)
	if err != nil {
		return false
	}
	defer s.Close()
	st, err := s.Query()
	return err == nil && st.State == svc.Running
}

// releaseDriver is for a new version of the driver or of this program.
func releaseDriver() error {
	if _, on := state(holdService); !on {
		return nil
	}
	return switchService(holdService, false)
}

type holder struct{}

func (holder) Execute(_ []string, asked <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	st <- svc.Status{State: svc.StartPending}
	// Another program may have a tunnel on another driver. This one would replace
	// an older one, for which all tunnels have to stop.
	if v, err := driver.RunningVersion(); err == nil && v < holdVersion {
		return false, uint32(windows.ERROR_OLD_WIN_VERSION)
	}
	removeLeftovers(holdAdapter)
	a, err := driver.CreateAdapter(holdAdapter, "WireGuard", &holdGUID)
	if err != nil {
		var code windows.Errno
		if !errors.As(err, &code) {
			code = windows.ERROR_GEN_FAILURE
		}
		return false, uint32(code)
	}
	defer runtime.KeepAlive(a) // or it would be closed when nobody needs a any more
	// It does not ask to hear of the end of Windows: until then the tunnels end,
	// and the driver must outlive them.
	st <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop}
	for r := range asked {
		switch r.Cmd {
		case svc.Interrogate:
			st <- r.CurrentStatus
		case svc.Stop:
			st <- svc.Status{State: svc.StopPending}
			a.Close()
			return false, 0
		}
	}
	return false, 0
}

// holdVersion is the driver in driverURL.
const holdVersion = 1<<16 | 1
