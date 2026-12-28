package vpn

import (
	"errors"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"network-mesh/internal/elevate"
)

// WatchEnds has nothing to do: Windows keeps the reason.
func WatchEnds() {}

// serviceOfVPN is the service that holds a connection, if there is one.
func serviceOfVPN(id string) string {
	m, name := split(id)
	switch m {
	case "wg":
		return serviceOf(name)
	case "zt":
		return ztService
	case "ovpn":
		if o, ours := findOwnOpenVPN(name); ours {
			return o.service()
		}
	}
	return ""
}

// Ended tells why a connection is off.
func Ended(id string) End {
	if id == tsID { // it stays on while it has no internet
		return EndUser
	}
	if s := serviceOfVPN(id); s != "" {
		return serviceEnd(s)
	}
	if m, name := split(id); m == "ovpn" {
		// OpenVPN's own window ends the engine with this signal.
		if b, err := readLog(name); err == nil && strings.Contains(string(b[max(0, len(b)-600):]), "SIGTERM") {
			return EndUser
		}
	}
	return EndUnknown
}

// serviceEnd is EndUser if somebody has stopped a service, and EndFault if it
// has ended by itself with an error. WireGuard and this program remove the
// service of a connection to turn it off, but also if it does not start.
func serviceEnd(name string) End {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return EndUnknown
	}
	defer windows.CloseServiceHandle(m)
	h, err := windows.OpenService(m, windows.StringToUTF16Ptr(name), windows.SERVICE_QUERY_STATUS)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return EndGone
	}
	if err != nil {
		return EndUnknown
	}
	s := mgr.Service{Name: name, Handle: h}
	defer s.Close()
	st, err := s.Query()
	switch {
	case err != nil || st.State != svc.Stopped:
		return EndUnknown
	case st.Win32ExitCode == 0 || st.Win32ExitCode == uint32(windows.ERROR_SERVICE_NEVER_STARTED):
		return EndUser
	}
	return EndFault
}

// CanReturn reports whether Return may work: Windows must not have to ask.
// OpenVPN connections of this program come back by themselves.
func CanReturn(id string) bool {
	if m, _ := split(id); m != "wg" && m != "zt" {
		return false
	}
	asks, can := elevate.Asks()
	return can && !asks
}

// Return turns a connection on again without a question.
func Return(_, id string) error {
	if !CanReturn(id) {
		return ErrAsks
	}
	_, done, err := elevate.Quietly("helper", "vpn", "up", id)
	if !done && err == nil {
		return ErrAsks
	}
	return coded(err)
}
