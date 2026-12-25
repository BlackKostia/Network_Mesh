package vpn

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"

	"network-mesh/internal/config"
	"network-mesh/internal/elevate"
)

const (
	ztService = "ZeroTierOneService"
	wgService = "WireGuardTunnel$"
	// The administrator's part leaves here what it finds. Users can only read it.
	scanKey = `SOFTWARE\Network_Mesh`
)

func programFiles(path ...string) string {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		dir = `C:\Program Files`
	}
	return filepath.Join(append([]string{dir}, path...)...)
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

// state returns whether a service exists and runs.
func state(name string) (there, on bool) {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false, false
	}
	defer windows.CloseServiceHandle(m)
	h, err := windows.OpenService(m, windows.StringToUTF16Ptr(name), windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return errors.Is(err, windows.ERROR_ACCESS_DENIED), false
	}
	s := mgr.Service{Name: name, Handle: h}
	defer s.Close()
	st, err := s.Query()
	return true, err == nil && (st.State == svc.Running || st.State == svc.StartPending)
}

func wireguardDir() string { return programFiles("WireGuard", "Data", "Configurations") }

// scanned returns what the last Scan has found.
func scanned() ([]string, bool) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, scanKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return nil, false
	}
	defer k.Close()
	names, _, err := k.GetStringsValue("WireGuard")
	return names, err == nil
}

func openvpnFolders() []string {
	home, _ := os.UserHomeDir()
	return []string{filepath.Join(home, "OpenVPN", "config"), programFiles("OpenVPN", "config"), programFiles("OpenVPN", "config-auto")}
}

// openvpnFiles returns the path of each configuration by its name.
func openvpnFiles() map[string]string {
	out := map[string]string{}
	for _, dir := range openvpnFolders() {
		// A configuration may have a folder of its own.
		files, _ := filepath.Glob(filepath.Join(dir, "*.ovpn"))
		inner, _ := filepath.Glob(filepath.Join(dir, "*", "*.ovpn"))
		for _, f := range append(files, inner...) {
			name := strings.TrimSuffix(filepath.Base(f), ".ovpn")
			if out[name] == "" {
				out[name] = f
			}
		}
	}
	return out
}

func openvpnGUI() string { return programFiles("OpenVPN", "bin", "openvpn-gui.exe") }

// openvpnOn reads the end of the connection's log, because OpenVPN tells its
// state to nobody else.
func openvpnOn(name string) bool {
	home, _ := os.UserHomeDir()
	b, err := os.ReadFile(filepath.Join(home, "OpenVPN", "log", name+".log"))
	if err != nil {
		return false
	}
	text := string(b)
	up := strings.LastIndex(text, "Initialization Sequence Completed")
	down := max(strings.LastIndex(text, "process exiting"), strings.LastIndex(text, "SIGTERM"), strings.LastIndex(text, "Exiting due to"))
	return up > down
}

// Find lists the VPNs.
func Find([]string) List {
	var out List
	if there, on := state(ztService); there {
		v := VPN{ID: "zt:", Kind: "ZeroTier", Name: "ZeroTier", On: on}
		if on {
			v.Devs = adapters("zerotier")
		}
		out.VPNs = append(out.VPNs, v)
	}
	if exists(programFiles("WireGuard", "wireguard.exe")) {
		names, ok := scanned()
		out.Hidden = !ok
		for _, n := range names {
			if nameRE.MatchString(n) {
				_, on := state(wgService + n)
				v := VPN{ID: "wg:" + n, Kind: "WireGuard", Name: n, On: on, Open: true}
				if on {
					v.Devs = []string{n}
				}
				out.VPNs = append(out.VPNs, v)
			}
		}
	}
	if exists(openvpnGUI()) {
		out.CanImport = true
		on := -1 // the only one that is on, whose adapter is certain
		devs := append(adapters("tap-windows"), adapters("openvpn data channel")...)
		for name := range openvpnFiles() {
			v := VPN{ID: "ovpn:" + name, Kind: "OpenVPN", Name: name, On: openvpnOn(name), Open: true}
			if v.On && on == -1 {
				on = len(out.VPNs)
			} else if v.On {
				on = -2
			}
			out.VPNs = append(out.VPNs, v)
		}
		if on >= 0 && len(devs) == 1 {
			out.VPNs[on].Devs = devs
		}
	}
	out.VPNs = sorted(out.VPNs)
	return out
}

// Scan asks the administrator to find configurations in protected folders. They
// stay in the registry.
func Scan(exe string) ([]string, error) {
	_, err := elevate.Run(exe, "helper", "vpn", "scan")
	return nil, err
}

func run(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", filepath.Base(name), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Set turns a VPN on or off.
func Set(exe, id string, on bool) error {
	word := map[bool]string{true: "up", false: "down"}[on]
	m, name := split(id)
	if m == "ovpn" {
		for _, v := range Find(nil).VPNs {
			if v.ID == id {
				// OpenVPN's own window asks for secrets. It may have to start first,
				// and then it stays, so do not wait for it.
				c := exec.Command(openvpnGUI(), "--command", map[bool]string{true: "connect", false: "disconnect"}[on], name)
				if err := c.Start(); err != nil {
					return err
				}
				go c.Wait()
				return nil
			}
		}
		return errUnknown
	}
	_, err := elevate.Run(exe, "helper", "vpn", word, id)
	return err
}

// switchService starts or stops a service and waits until it has done so.
func switchService(name string, on bool) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(name)
	if err != nil {
		return err
	}
	defer s.Close()
	want := svc.Stopped
	if on {
		want = svc.Running
		err = s.Start()
	} else {
		// ZeroTier can end before it has answered, which counts as an error.
		_, err = s.Control(svc.Stop)
	}
	for range 120 {
		st, qerr := s.Query()
		if qerr != nil {
			return qerr
		}
		if st.State == want {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("the service %s does not react: %w", name, cmp.Or(err, error(windows.ERROR_TIMEOUT)))
}

// Helper does the administrator's part.
func Helper(args []string, _ io.Writer) error {
	wireguard := programFiles("WireGuard", "wireguard.exe")
	if len(args) == 1 && args[0] == "scan" {
		names := []string{}
		for _, suffix := range []string{".conf.dpapi", ".conf"} {
			files, _ := filepath.Glob(filepath.Join(wireguardDir(), "*"+suffix))
			for _, f := range files {
				names = append(names, strings.TrimSuffix(filepath.Base(f), suffix))
			}
		}
		k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, scanKey, registry.SET_VALUE|registry.WOW64_64KEY)
		if err != nil {
			return err
		}
		defer k.Close()
		return k.SetStringsValue("WireGuard", names)
	}
	if len(args) != 2 || args[0] != "up" && args[0] != "down" {
		return errors.New("bad request")
	}
	up := args[0] == "up"
	m, name := split(args[1])
	switch {
	case m == "zt":
		return switchService(ztService, up)
	case m == "wg" && nameRE.MatchString(name):
		if !up {
			return run(wireguard, "/uninstalltunnelservice", name)
		}
		for _, suffix := range []string{".conf.dpapi", ".conf"} {
			if f := filepath.Join(wireguardDir(), name+suffix); exists(f) {
				return run(wireguard, "/installtunnelservice", f)
			}
		}
	}
	return errUnknown
}

// Import gives a file to OpenVPN. WireGuard takes them only in its own window.
func Import(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if strings.Contains(string(b), "[Interface]") {
		if err := exec.Command(programFiles("WireGuard", "wireguard.exe")).Start(); err != nil {
			return "", &config.Error{Code: "vpn_plugin"}
		}
		return "", &config.Error{Code: "vpn_own_window"}
	}
	if !exists(openvpnGUI()) {
		return "", &config.Error{Code: "vpn_plugin"}
	}
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	to := filepath.Join(openvpnFolders()[0], name+".ovpn")
	if openvpnFiles()[name] != "" {
		return "", &config.Error{Code: "vpn_name_taken", Detail: name}
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return "", err
	}
	return "ovpn:" + name, os.WriteFile(to, b, 0o600)
}

// Remove is left to the programs that the connections belong to.
func Remove(string) error { return errUnknown }

// Log returns the end of an OpenVPN connection's log.
func Log(id string) ([]string, error) {
	m, name := split(id)
	if m != "ovpn" || filepath.Base(name) != name {
		return nil, nil
	}
	home, _ := os.UserHomeDir()
	b, err := os.ReadFile(filepath.Join(home, "OpenVPN", "log", name+".log"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(b), "\r", "")), "\n")
	return lines[max(0, len(lines)-300):], err
}

// adapters lists the running adapters whose driver has a certain name.
func adapters(driver string) (out []string) {
	list, err := winipcfg.GetAdaptersAddresses(windows.AF_UNSPEC, 0)
	if err != nil {
		return nil
	}
	for _, a := range list {
		if a.OperStatus == winipcfg.IfOperStatusUp && strings.Contains(strings.ToLower(a.Description()), driver) {
			out = append(out, a.FriendlyName())
		}
	}
	return out
}
