package vpn

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"golang.zx2c4.com/wireguard/windows/conf"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"

	"network-mesh/internal/config"
	"network-mesh/internal/elevate"
	"network-mesh/internal/netbird"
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

// starts reports whether Windows starts a service by itself.
func starts(name string) string {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return ""
	}
	defer windows.CloseServiceHandle(m)
	h, err := windows.OpenService(m, windows.StringToUTF16Ptr(name), windows.SERVICE_QUERY_CONFIG)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return "no"
	} else if err != nil {
		return ""
	}
	s := mgr.Service{Name: name, Handle: h}
	defer s.Close()
	c, err := s.Config()
	if err != nil {
		return ""
	}
	return autoOf(c.StartType == mgr.StartAutomatic)
}

// ztTool is the program behind the service, which is its command line too.
var (
	ztTool  string
	ztFlags = []string{"-q"}
)

func findZeroTier() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(ztService)
	if err != nil {
		return err
	}
	defer s.Close()
	c, err := s.Config()
	if err != nil {
		return err
	}
	words, err := windows.DecomposeCommandLine(c.BinaryPathName)
	if err != nil || len(words) == 0 {
		return errUnknown
	}
	ztTool = words[0]
	return nil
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

var openedRE = regexp.MustCompile(`device \[([^\]\r\n]+)\] opened`)

// readLog reads the log of an OpenVPN connection. OpenVPN or a virus scanner may
// hold the file for a moment.
func readLog(name string) (b []byte, err error) {
	home, _ := os.UserHomeDir()
	for range 5 {
		b, err = os.ReadFile(filepath.Join(home, "OpenVPN", "log", name+".log"))
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	return b, err
}

// openvpnOn reads the end of the connection's log, because OpenVPN tells its
// state to nobody else. After a crash or a power cut the log still says that the
// connection is on, so its adapter has to be up too.
func openvpnOn(name string) (dev string, on bool) {
	b, err := readLog(name)
	if err != nil {
		return "", false
	}
	text := string(b)
	up := strings.LastIndex(text, "Initialization Sequence Completed")
	down := max(strings.LastIndex(text, "process exiting"), strings.LastIndex(text, "SIGTERM"), strings.LastIndex(text, "Exiting due to"))
	if up <= down {
		return "", false
	}
	if all := openedRE.FindAllStringSubmatch(text, -1); len(all) > 0 {
		dev = all[len(all)-1][1]
	}
	return dev, slices.Contains(adapters(""), dev)
}

// Find lists the VPNs.
func Find([]string) List {
	out := List{CanImport: true, VPNs: tailscale()} // or it says which program is missing
	for i, v := range out.VPNs {
		if starts("Tailscale") == "yes" {
			out.VPNs[i].Auto = autoOf(v.On) // it returns to what it was
		}
	}
	for _, v := range netBird() {
		if !v.Login {
			v.Auto = starts("Netbird")
		}
		out.VPNs = append(out.VPNs, v)
	}
	if there, on := state(ztService); there {
		v := VPN{ID: "zt:", Kind: "ZeroTier", Name: "ZeroTier", On: on, Edit: true, Auto: starts(ztService)}
		if on {
			v.Devs = adapters("zerotier")
		}
		out.VPNs = append(out.VPNs, v)
	}
	if exists(programFiles("WireGuard", "wireguard.exe")) {
		names, ok := scanned()
		only := registered(onlyValue)
		out.Hidden = !ok
		for _, n := range names {
			if nameRE.MatchString(n) {
				_, on := state(wgService + n)
				v := VPN{ID: "wg:" + n, Kind: "WireGuard", Name: n, On: on, Open: true, Remove: true, CanOnly: true, Only: slices.Contains(only, n), Auto: starts(wgService + n)}
				if on {
					v.Devs = []string{n}
				}
				out.VPNs = append(out.VPNs, v)
			}
		}
	}
	if exists(openvpnGUI()) {
		for name, file := range openvpnFiles() {
			v := VPN{ID: "ovpn:" + name, Kind: "OpenVPN", Name: name, Open: true, Remove: true, CanOnly: true, Auto: "no"}
			if filepath.Base(filepath.Dir(file)) == "config-auto" {
				v.Auto = starts("OpenVPNService")
			}
			if b, err := os.ReadFile(file); err == nil {
				v.Only = isOnlyOpenVPN(string(b))
			}
			if dev, on := openvpnOn(name); on {
				v.On, v.Devs = true, []string{dev}
			}
			out.VPNs = append(out.VPNs, v)
		}
	}
	out.VPNs = sorted(out.VPNs)
	out.Needs = needsHere(out.VPNs)
	return out
}

// Scan asks the administrator to find configurations in protected folders. They
// stay in the registry.
func Scan(exe string) ([]string, error) {
	_, err := elevate.Run(exe, "helper", "vpn", "scan")
	return nil, err
}

func system(name string, args ...string) (string, error) {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := c.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s: %w: %s", filepath.Base(name), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func run(name string, args ...string) error {
	_, err := system(name, args...)
	return err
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
	if id == tsID {
		return setTailscale(exe, on)
	}
	if id == nbID {
		return setNetBird(exe, on)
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
		if !on && st.State == svc.Running {
			_, err = s.Control(svc.Stop) // it could not take the first one while starting
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("the service %s does not react: %w", name, cmp.Or(err, error(windows.ERROR_TIMEOUT)))
}

// Helper does the administrator's part.
func Helper(args []string, out io.Writer) error {
	wireguard := programFiles("WireGuard", "wireguard.exe")
	switch {
	case len(args) > 0 && args[0] == "zt":
		if err := findZeroTier(); err != nil {
			return err
		}
		return ztHelper(args[1:], out)
	case len(args) == 1 && args[0] == "scan":
		return scan()
	case len(args) == 2 && args[0] == "add":
		return addWireGuard(args[1])
	case len(args) == 2 && args[0] == "remove":
		return remove(args[1])
	case len(args) == 2 && args[0] == "start":
		return startHelper(args[1])
	case len(args) == 2 && (args[0] == "only" || args[0] == "whole"):
		m, name := split(args[1])
		if m != "wg" {
			return errUnknown
		}
		return onlyHelper(name, args[0] == "only")
	case len(args) != 2 || args[0] != "up" && args[0] != "down":
		return errors.New("bad request")
	}
	up := args[0] == "up"
	m, name := split(args[1])
	switch {
	case m == "zt":
		return switchService(ztService, up)
	case m == "ts":
		return wantTailscale(up)
	case m == "nb" && !up:
		return netbird.Down()
	case m == "wg" && nameRE.MatchString(name):
		if !up {
			return stopWireGuard(name)
		}
		if f := wireguardFile(name); f != "" {
			return run(wireguard, "/installtunnelservice", f)
		}
	}
	return errUnknown
}

// WireGuard encrypts the files in its folder whenever its own window is open.
var wireguardSuffixes = []string{".conf.dpapi", ".conf"}

func wireguardFile(name string) string {
	for _, suffix := range wireguardSuffixes {
		if f := filepath.Join(wireguardDir(), name+suffix); exists(f) {
			return f
		}
	}
	return ""
}

// scan leaves the names of the WireGuard connections for Find.
func scan() error {
	names := []string{}
	for _, suffix := range wireguardSuffixes {
		files, _ := filepath.Glob(filepath.Join(wireguardDir(), "*"+suffix))
		for _, f := range files {
			if n := strings.TrimSuffix(filepath.Base(f), suffix); !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, scanKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringsValue("WireGuard", names)
}

// addWireGuard copies a configuration to where only the administrator and
// WireGuard itself can read it.
func addWireGuard(path string) error {
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := checkWireGuard(name, string(b)); err != nil {
		return err
	}
	if wireguardFile(name) != "" {
		return fmt.Errorf("there is a network named %q already", name)
	}
	// WireGuard makes these folders when its window opens for the first time.
	dir := wireguardDir()
	for _, d := range []string{filepath.Dir(dir), dir} {
		if exists(d) {
			continue
		}
		if err := errors.Join(os.Mkdir(d, 0o700), onlyAdmins(d)); err != nil {
			return err
		}
	}
	file := filepath.Join(dir, name+".conf")
	err = errors.Join(os.WriteFile(file, nil, 0o600), onlyAdmins(file))
	if err == nil {
		err = os.WriteFile(file, b, 0o600) // the key only after nobody else can read it
	}
	if err != nil {
		os.Remove(file)
		return err
	}
	return scan()
}

// onlyAdmins lets nobody but administrators and the system open a file or a
// folder with what comes into it.
func onlyAdmins(path string) error {
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

func checkWireGuard(name, text string) error {
	if !nameRE.MatchString(name) || !conf.TunnelNameIsValid(name) {
		return &config.Error{Code: "bad_vpn_name", Detail: name}
	}
	if _, err := conf.FromWgQuick(text, name); err != nil {
		return &config.Error{Code: "vpn_file", Detail: err.Error()}
	}
	return nil
}

// stopWireGuard turns a connection off. WireGuard only marks its service as
// deleted if that cannot stop at the moment, and then the connection stays on.
func stopWireGuard(name string) error {
	if err := switchService(wgService+name, false); err != nil {
		return err
	}
	return run(programFiles("WireGuard", "wireguard.exe"), "/uninstalltunnelservice", name)
}

func remove(id string) error {
	m, name := split(id)
	if !nameRE.MatchString(name) && m == "wg" || filepath.Base(name) != name {
		return errUnknown
	}
	if m == "ovpn" {
		for _, dir := range openvpnFolders()[1:] {
			if f := filepath.Join(dir, name+".ovpn"); exists(f) {
				return os.Remove(f)
			}
		}
	}
	if m != "wg" || wireguardFile(name) == "" {
		return errUnknown
	}
	if there, _ := state(wgService + name); there {
		if err := stopWireGuard(name); err != nil {
			return err
		}
	}
	for f := wireguardFile(name); f != ""; f = wireguardFile(name) {
		if err := os.Remove(f); err != nil {
			return err
		}
	}
	return scan()
}

// Import gives a file to WireGuard or OpenVPN.
func Import(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if strings.Contains(string(b), "[Interface]") {
		if !exists(programFiles("WireGuard", "wireguard.exe")) {
			return "", &config.Error{Code: "vpn_no_app", Detail: "WireGuard"}
		}
		if err := checkWireGuard(name, string(b)); err != nil {
			return "", err
		}
		if known, _ := scanned(); slices.Contains(known, name) {
			return "", &config.Error{Code: "vpn_name_taken", Detail: name}
		}
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		_, err = elevate.Run(exe, "helper", "vpn", "add", path)
		return "wg:" + name, err
	}
	if !exists(openvpnGUI()) {
		return "", &config.Error{Code: "vpn_no_app", Detail: "OpenVPN"}
	}
	if openvpnFiles()[name] != "" {
		return "", &config.Error{Code: "vpn_name_taken", Detail: name}
	}
	// A folder of its own, as OpenVPN makes it, because files such as ca.crt often
	// have the same name.
	dir := filepath.Join(openvpnFolders()[0], name)
	// Everything is read first, so that no keys stay behind if a file is missing.
	parts := map[string][]byte{name + ".ovpn": b}
	for _, f := range openvpnParts(string(b)) {
		part, err := os.ReadFile(filepath.Join(filepath.Dir(path), f))
		if errors.Is(err, os.ErrNotExist) {
			return "", &config.Error{Code: "vpn_part", Detail: f}
		} else if err != nil {
			return "", err
		}
		parts[f] = part
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	for f, part := range parts {
		if err := os.WriteFile(filepath.Join(dir, f), part, 0o600); err != nil {
			for f := range parts {
				os.Remove(filepath.Join(dir, f))
			}
			os.Remove(dir)
			return "", err
		}
	}
	return "ovpn:" + name, nil
}

// openvpnParts lists the files next to a configuration that it needs.
func openvpnParts(text string) (out []string) {
	for line := range strings.Lines(text) {
		w := strings.Fields(line)
		if len(w) < 2 || !slices.Contains([]string{"ca", "cert", "key", "pkcs12", "tls-auth", "tls-crypt", "tls-crypt-v2", "secret", "extra-certs", "crl-verify", "auth-user-pass"}, w[0]) {
			continue
		}
		f := w[1]
		if _, rest, ok := strings.Cut(line, `"`); ok { // a name with spaces
			f, _, _ = strings.Cut(rest, `"`)
		}
		if f != "[inline]" && filepath.Base(f) == f && filepath.IsLocal(f) && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// Remove deletes a connection.
func Remove(id string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	m, name := split(id)
	if file := openvpnFiles()[name]; m == "ovpn" && file != "" {
		if _, on := openvpnOn(name); on {
			if err := Set(exe, id, false); err != nil {
				return err
			}
		}
		if strings.HasPrefix(file, openvpnFolders()[0]) { // the user's own
			b, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			if dir := filepath.Dir(file); dir != openvpnFolders()[0] {
				for _, f := range openvpnParts(string(b)) {
					os.Remove(filepath.Join(dir, f))
				}
				defer os.Remove(dir) // only if nothing else is there
			}
			return os.Remove(file)
		}
	}
	_, err = elevate.Run(exe, "helper", "vpn", "remove", id)
	return err
}

// Log returns the end of an OpenVPN connection's log.
func Log(id string) ([]string, error) {
	m, name := split(id)
	if m != "ovpn" || filepath.Base(name) != name {
		return nil, nil
	}
	b, err := readLog(name)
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
