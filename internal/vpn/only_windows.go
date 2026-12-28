package vpn

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"network-mesh/internal/config"
	"network-mesh/internal/elevate"
)

// SetOnly leaves a VPN to chosen programs or gives it the whole computer again.
// A running one connects anew.
func SetOnly(exe, id string, on bool) error {
	m, name := split(id)
	_, ours := findOwnOpenVPN(name)
	switch {
	case m == "wg" || m == "ovpn" && ours:
		_, err := elevate.Run(exe, "helper", "vpn", map[bool]string{true: "only", false: "whole"}[on], id)
		return coded(err)
	case m == "ovpn":
		file, ok := openvpnFiles()[name]
		if !ok {
			return errUnknown
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if err := os.WriteFile(file, []byte(onlyOpenVPN(string(b), on)), 0o600); err != nil {
			if errors.Is(err, os.ErrPermission) {
				return &config.Error{Code: "vpn_protected", Detail: file}
			}
			return err
		}
		if _, runs := openvpnOn(name); runs {
			c := exec.Command(openvpnGUI(), "--command", "reconnect", name)
			if err := c.Start(); err != nil {
				return err
			}
			go c.Wait()
		}
		return nil
	}
	return errUnknown
}

// Share keeps a WireGuard network, which takes the whole internet, from closing
// every other adapter, so that devices at home can use it too, or gives that back.
func Share(exe, id string, on bool) error {
	if m, _ := split(id); m != "wg" {
		return errUnknown
	}
	_, err := elevate.Run(exe, "helper", "vpn", map[bool]string{true: "share", false: "unshare"}[on], id)
	return coded(err)
}

func shareHelper(name, how string) error {
	if !nameRE.MatchString(name) || wireguardFile(name) == "" {
		return errUnknown
	}
	// From now on, arrange leaves it as it is.
	if slices.Contains(registered(openedValue), name) {
		if err := register(openedValue, name, false); err != nil {
			return err
		}
	}
	if err := asSystem(name, how); err != nil {
		return err
	}
	if _, runs := state(serviceOf(name)); !runs {
		return nil
	}
	return restartWireGuard(name)
}

func registered(value string) []string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, scanKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return nil
	}
	defer k.Close()
	l, _, _ := k.GetStringsValue(value)
	return l
}

const (
	onlyValue   = "WireGuardOnly"
	sharedValue = "WireGuardShared" // the networks that besides has changed
	openedValue = "WireGuardOpened" // those of them that arrange has changed
)

// register adds a name to such a list or takes it away.
func register(value, name string, on bool) error {
	names := slices.DeleteFunc(registered(value), func(n string) bool { return n == name })
	if on {
		names = append(names, name)
	}
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, scanKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringsValue(value, names)
}

// isOnly reports whether a WireGuard connection is left to chosen programs.
func isOnly(name string) bool {
	if isOwned(name) {
		return exists(filepath.Join(ownDir(), name+onlyMark))
	}
	return slices.Contains(registered(onlyValue), name)
}

// onlyHelper is the administrator's part for WireGuard.
func onlyHelper(name string, on bool) error {
	if !nameRE.MatchString(name) || wireguardFile(name) == "" {
		return errUnknown
	}
	if err := asSystem(name, map[bool]string{true: "only", false: "whole"}[on]); err != nil {
		return err
	}
	if !isOwned(name) {
		if err := register(onlyValue, name, on); err != nil {
			return err
		}
	}
	if _, runs := state(serviceOf(name)); !runs {
		return nil
	}
	return errors.Join(restartWireGuard(name), closeAgain())
}

const (
	systemService = "NetworkMeshVPN"
	systemResult  = "WireGuardResult"
)

// asSystem has the system's own account change the file, which WireGuard
// encrypts for that account. A service that lives for a moment does it.
func asSystem(name, how string) error {
	exe, err := installed()
	if err != nil {
		return err
	}
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, scanKey, registry.SET_VALUE|registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	k.DeleteValue(systemResult)
	defer k.DeleteValue(systemResult)
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	if old, err := m.OpenService(systemService); err == nil {
		old.Delete()
		old.Close()
		time.Sleep(time.Second)
	}
	s, err := m.CreateService(systemService, exe, mgr.Config{DisplayName: "Network_Mesh settings of a VPN", StartType: mgr.StartManual}, "vpnservice", name, how)
	if err != nil {
		return err
	}
	defer s.Close()
	defer s.Delete()
	if err := s.Start(); err != nil {
		return err
	}
	for range 80 {
		time.Sleep(250 * time.Millisecond)
		if said, _, err := k.GetStringValue(systemResult); err == nil {
			if said != "" {
				return errors.New(said)
			}
			return nil
		}
	}
	return windows.ERROR_TIMEOUT
}

// RunService is that service, or the one of a session.
func RunService(args []string) error {
	switch {
	case len(args) == 1 && args[0] == "driver":
		return svc.Run(holdService, holder{})
	case len(args) == 2:
		return svc.Run(systemService, rewriter{args[0], args[1]})
	case len(args) == 3 && (args[0] == "edit" || args[0] == "editall" || args[0] == "keys") && nameRE.MatchString(args[1]) && pipeRE.MatchString(args[2]):
		return svc.Run(editingService(args[0], args[1]), &editing{subject: wgSubject{args[1]}, pipe: args[2], what: args[0]})
	case len(args) == 3 && args[0] == "editovpn" && nameRE.MatchString(args[1]) && pipeRE.MatchString(args[2]):
		for _, o := range ownOpenVPNs() {
			if o.key == args[1] {
				return svc.Run(editService+"ovpn$"+o.key, &editing{subject: o, pipe: args[2], what: "editall"})
			}
		}
	}
	return errUnknown
}

type rewriter struct{ name, how string }

func (r rewriter) Execute(_ []string, _ <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	st <- svc.Status{State: svc.Running}
	said := ""
	if err := rewrite(r.name, r.how); err != nil {
		said = err.Error()
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, scanKey, registry.SET_VALUE|registry.WOW64_64KEY); err == nil {
		k.SetStringValue(systemResult, said)
		k.Close()
	}
	return false, 0
}

// rewrite changes the file of a connection: "only" and "whole" are for SetOnly,
// and "seal" finishes a new one.
func rewrite(name, how string) error {
	if !nameRE.MatchString(name) {
		return errUnknown
	}
	text, err := readWireGuard(name)
	if err != nil {
		return err
	}
	if how == "seal" {
		text, err = withoutCommands(name, text)
	} else if how == "share" {
		// Kept apart from the file, which "Change" writes without comments.
		was := text
		if text = besides(text); text == was {
			return nil
		}
		if err := register(sharedValue, name, true); err != nil {
			return err
		}
	} else if how == "unshare" {
		if !slices.Contains(registered(sharedValue), name) {
			return nil
		}
		text = alone(text)
	} else {
		text = onlyWireGuard(text, how == "only")
	}
	if err != nil {
		return err
	}
	err = writeWireGuard(name, text)
	if err == nil && how == "unshare" {
		err = register(sharedValue, name, false)
	}
	if err != nil || how == "seal" || how == "share" || how == "unshare" || !isOwned(name) {
		return err
	}
	mark := filepath.Join(ownDir(), name+onlyMark)
	if how == "only" {
		return os.WriteFile(mark, nil, 0o600)
	}
	if err := os.Remove(mark); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
