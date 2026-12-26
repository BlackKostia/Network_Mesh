package vpn

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"golang.zx2c4.com/wireguard/windows/conf/dpapi"

	"network-mesh/internal/config"
	"network-mesh/internal/elevate"
)

// SetOnly leaves a VPN to chosen programs or gives it the whole computer again.
// A running one connects anew.
func SetOnly(exe, id string, on bool) error {
	m, name := split(id)
	switch m {
	case "wg":
		_, err := elevate.Run(exe, "helper", "vpn", map[bool]string{true: "only", false: "whole"}[on], id)
		return err
	case "ovpn":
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

func registered(value string) []string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, scanKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return nil
	}
	defer k.Close()
	l, _, _ := k.GetStringsValue(value)
	return l
}

const onlyValue = "WireGuardOnly"

// onlyHelper is the administrator's part for WireGuard.
func onlyHelper(name string, on bool) error {
	if !nameRE.MatchString(name) || wireguardFile(name) == "" {
		return errUnknown
	}
	if err := asSystem(name, on); err != nil {
		return err
	}
	names := slices.DeleteFunc(registered(onlyValue), func(n string) bool { return n == name })
	if on {
		names = append(names, name)
	}
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, scanKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetStringsValue(onlyValue, names); err != nil {
		return err
	}
	if _, runs := state(wgService + name); !runs {
		return nil
	}
	if err := stopWireGuard(name); err != nil {
		return err
	}
	for range 40 { // Windows removes the service a little later
		if there, _ := state(wgService + name); !there {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	return run(programFiles("WireGuard", "wireguard.exe"), "/installtunnelservice", wireguardFile(name))
}

const (
	systemService = "NetworkMeshVPN"
	systemResult  = "WireGuardResult"
)

// asSystem has the system's own account change the file, which WireGuard
// encrypts for that account. A service that lives for a moment does it.
func asSystem(name string, on bool) error {
	exe, err := os.Executable()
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
	s, err := m.CreateService(systemService, exe, mgr.Config{DisplayName: "Network_Mesh settings of a VPN", StartType: mgr.StartManual}, "vpnservice", name, fmt.Sprint(on))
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

// RunService is that service.
func RunService(args []string) error {
	if len(args) != 2 {
		return errUnknown
	}
	return svc.Run(systemService, rewriter{args[0], args[1] == "true"})
}

type rewriter struct {
	name string
	on   bool
}

func (r rewriter) Execute(_ []string, _ <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	st <- svc.Status{State: svc.Running}
	said := ""
	if err := rewrite(r.name, r.on); err != nil {
		said = err.Error()
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, scanKey, registry.SET_VALUE|registry.WOW64_64KEY); err == nil {
		k.SetStringValue(systemResult, said)
		k.Close()
	}
	return false, 0
}

func rewrite(name string, on bool) error {
	if !nameRE.MatchString(name) {
		return errUnknown
	}
	file := wireguardFile(name)
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	secret := filepath.Ext(file) == ".dpapi"
	if secret {
		if b, err = dpapi.Decrypt(b, name); err != nil {
			return err
		}
	}
	text := onlyWireGuard(string(b), on)
	if err := checkWireGuard(name, text); err != nil {
		return err
	}
	b = []byte(text)
	if secret {
		if b, err = dpapi.Encrypt(b, name); err != nil {
			return err
		}
	}
	// The new file takes the place of the old one only when it is complete.
	next := filepath.Join(filepath.Dir(file), name+".new")
	defer os.Remove(next)
	err = errors.Join(os.WriteFile(next, nil, 0o600), onlyAdmins(next))
	if err == nil {
		err = os.WriteFile(next, b, 0o600)
	}
	if err != nil {
		return err
	}
	return os.Rename(next, file)
}
