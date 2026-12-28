package vpn

import (
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// NetworkManager tells why a connection ends only once, in a signal that names
// its active connection. That is gone right after, so its UUID is noted before.
type nmEnds struct {
	mu    sync.Mutex
	uuids map[dbus.ObjectPath]string
	why   map[string]End // by UUID
}

var ends = nmEnds{uuids: map[dbus.ObjectPath]string{}, why: map[string]End{}}

const (
	nmActive  = nmName + ".Connection.Active"
	nmVPN     = nmName + ".VPN.Connection"
	nmOn      = 2 // NM_ACTIVE_CONNECTION_STATE_ACTIVATED
	nmOff     = 4 // NM_ACTIVE_CONNECTION_STATE_DEACTIVATED
	nmVPNFail = 6 // NM_VPN_CONNECTION_STATE_FAILED
	nmVPNOff  = 7 // NM_VPN_CONNECTION_STATE_DISCONNECTED
)

// endOf translates NMActiveConnectionStateReason, which VPNs share.
func endOf(reason uint32) End {
	switch reason {
	case 2, 11: // the user has turned it off, or deleted it
		return EndUser
	case 9, 10: // no secrets, or the server refused them
		return EndLogin
	case 0, 1:
		return EndUnknown
	}
	return EndFault
}

// WatchEnds keeps listening.
func WatchEnds() {
	for ; ; time.Sleep(10 * time.Second) {
		if err := ends.listen(); err != nil {
			log.Printf("NetworkManager: %v", err)
		}
	}
}

func (e *nmEnds) listen() error {
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer bus.Close()
	for _, name := range []string{nmActive, nmVPN} {
		if err := bus.AddMatchSignal(dbus.WithMatchInterface(name), dbus.WithMatchSender(nmName)); err != nil {
			return err
		}
	}
	const busName = "org.freedesktop.DBus"
	if err := bus.AddMatchSignal(dbus.WithMatchInterface(busName), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchSender(busName), dbus.WithMatchArg(0, nmName)); err != nil {
		return err
	}
	signals := make(chan *dbus.Signal, 64)
	bus.Signal(signals)
	// Any program can send a signal straight to this one, past the matches
	// above. Only the bus itself says truly who has sent it.
	var owner string
	bus.BusObject().Call(busName+".GetNameOwner", 0, nmName).Store(&owner) // none while it is not running
	uuidOf := func(path dbus.ObjectPath) {
		e.mu.Lock()
		known := e.uuids[path] != ""
		e.mu.Unlock()
		if known {
			return
		}
		if v, err := bus.Object(nmName, path).GetProperty(nmActive + ".Uuid"); err == nil {
			if id, ok := v.Value().(string); ok {
				e.mu.Lock()
				e.uuids[path] = id
				e.mu.Unlock()
			}
		}
	}
	if v, err := bus.Object(nmName, "/org/freedesktop/NetworkManager").GetProperty(nmName + ".ActiveConnections"); err == nil {
		paths, _ := v.Value().([]dbus.ObjectPath)
		for _, p := range paths {
			uuidOf(p)
		}
	}
	for s := range signals {
		if s.Sender == busName && s.Name == busName+".NameOwnerChanged" && len(s.Body) == 3 && s.Body[0] == nmName {
			owner, _ = s.Body[2].(string)
			e.mu.Lock()
			clear(e.uuids) // a new NetworkManager counts from the beginning
			e.mu.Unlock()
			continue
		}
		if owner == "" || s.Sender != owner || len(s.Body) < 2 {
			continue
		}
		state, ok1 := s.Body[0].(uint32)
		reason, ok2 := s.Body[1].(uint32)
		if !ok1 || !ok2 {
			continue
		}
		member := s.Name[strings.LastIndex(s.Name, ".")+1:]
		if member == "StateChanged" && state < nmOff-1 {
			uuidOf(s.Path) // still there
		}
		e.note(s.Path, member, state, reason)
	}
	return nil // the bus is gone
}

// note takes a signal. Both kinds come for a VPN, and the one of the VPN knows
// more about its end.
func (e *nmEnds) note(path dbus.ObjectPath, member string, state, reason uint32) {
	e.mu.Lock()
	defer e.mu.Unlock()
	id := e.uuids[path]
	if id == "" {
		return
	}
	switch {
	case member == "StateChanged" && state == nmOn:
		delete(e.why, id)
	case member == "StateChanged" && state == nmOff, member == "VpnStateChanged" && (state == nmVPNFail || state == nmVPNOff):
		end := endOf(reason)
		if member == "VpnStateChanged" && state == nmVPNFail && end == EndUnknown {
			end = EndFault // such as a server that has come back in the middle
		}
		if end != EndUnknown || e.why[id] == EndUnknown {
			e.why[id] = end
		}
		if member == "VpnStateChanged" && state == nmVPNOff {
			delete(e.uuids, path)
		}
	}
	if len(e.uuids) > 500 { // of connections that are no VPNs
		clear(e.uuids)
	}
}

// Ended tells why a connection is off.
func Ended(id string) End {
	m, name := split(id)
	if u, ok := units[m]; ok && nameRE.MatchString(name) {
		return unitEnd(u.unit + name + ".service")
	}
	switch m {
	case "nm":
		ends.mu.Lock()
		defer ends.mu.Unlock()
		return ends.why[name]
	case "zt":
		return unitEnd(ztUnit)
	case "ts": // it stays on while it has no internet
		return EndUser
	}
	return EndUnknown
}

func unitEnd(unit string) End {
	out, err := system("systemctl", "show", "-p", "Result", "--value", unit)
	switch strings.TrimSpace(out) {
	case "success":
		return EndUser
	case "":
		return EndUnknown
	}
	if err != nil {
		return EndUnknown
	}
	return EndFault
}

// CanReturn reports whether Return may work. Services of the system need the
// administrator's password.
func CanReturn(id string) bool { return strings.HasPrefix(id, "nm:") }

// neverSaved reads NMSettingSecretFlags, a set of bits. A password with 2 in it
// has to be typed by somebody.
func neverSaved(flags string) bool {
	n, err := strconv.ParseUint(strings.TrimSpace(flags), 0, 32)
	return err == nil && n&2 != 0
}

// Return turns a connection on again without a question.
func Return(_, id string) error {
	m, uuid := split(id)
	if m != "nm" || !uuidRE.MatchString(uuid) {
		return ErrAsks
	}
	data, err := system("nmcli", "-g", "vpn.data", "connection", "show", uuid)
	if err != nil {
		return err
	}
	for f := range strings.SplitSeq(data, ",") {
		k, v, _ := strings.Cut(f, "=")
		if strings.HasSuffix(strings.TrimSpace(k), "-flags") && neverSaved(v) {
			return ErrAsks
		}
	}
	_, err = system("nmcli", "--wait", "40", "connection", "up", "uuid", uuid)
	return err
}
