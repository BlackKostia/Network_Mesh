package vpn

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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
	"network-mesh/internal/netsetup"
	"network-mesh/internal/ovpn"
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

// state returns whether a service exists and runs, or is about to.
func state(name string) (there, on bool) {
	there, st := serviceState(name)
	return there, st == svc.Running || st == svc.StartPending
}

// serviceState returns 0 for a state that is not known.
func serviceState(name string) (there bool, st svc.State) {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false, 0
	}
	defer windows.CloseServiceHandle(m)
	h, err := windows.OpenService(m, windows.StringToUTF16Ptr(name), windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return errors.Is(err, windows.ERROR_ACCESS_DENIED), 0
	}
	s := mgr.Service{Name: name, Handle: h}
	defer s.Close()
	q, err := s.Query()
	if err != nil {
		return true, 0
	}
	return true, q.State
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
	dev = ovpn.Device(text)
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
	if there, st := serviceState(ztService); there {
		on := st == svc.Running || st == svc.StartPending
		v := VPN{ID: "zt:", Kind: "ZeroTier", Name: "ZeroTier", On: on, Starting: st == svc.StartPending, Edit: true, Auto: starts(ztService)}
		if on {
			v.Devs = adapters("zerotier")
		}
		out.VPNs = append(out.VPNs, v)
	}
	wg := func(service, n string, only bool) VPN {
		_, st := serviceState(service + n)
		on := st == svc.Running || st == svc.StartPending
		v := VPN{ID: "wg:" + n, Kind: "WireGuard", Name: n, On: on, Starting: st == svc.StartPending, Edit: true, Ask: true, Remove: true, CanOnly: true, Only: only, Auto: starts(service + n)}
		if on {
			v.Devs = []string{n}
		}
		return v
	}
	mine, mineOnly := owned()
	for _, n := range mine {
		v := wg(ownService, n, slices.Contains(mineOnly, n))
		v.Twin = twin(n)
		out.VPNs = append(out.VPNs, v)
	}
	services := wireguardServices()
	shown := slices.Clone(mine)
	if hasWireGuard() {
		names, ok := scanned()
		for n, file := range services { // whatever is on needs no scan
			if !inWireGuardDir(file) { // shown below, whatever else has its name
				names = slices.DeleteFunc(names, func(x string) bool { return strings.EqualFold(x, n) })
			} else if !hasName(names, n) {
				names = append(names, n)
			}
		}
		only := registered(onlyValue)
		out.Hidden = !ok
		for _, n := range names {
			if nameRE.MatchString(n) && !hasName(mine, n) {
				v := wg(wgService, n, slices.Contains(only, n))
				v.Open = true
				out.VPNs = append(out.VPNs, v)
				shown = append(shown, n)
			}
		}
	}
	for n, file := range services {
		if nameRE.MatchString(n) && !hasName(shown, n) {
			v := wg(wgService, n, false)
			// Its file belongs to whoever made the service. If the service does
			// not name one, it is a part of another program.
			v.Edit, v.CanOnly, v.Remove = false, false, file != ""
			out.VPNs = append(out.VPNs, v)
		}
	}
	for _, o := range ownOpenVPNs() {
		out.VPNs = append(out.VPNs, o.vpn())
	}
	if exists(openvpnGUI()) {
		for name, file := range openvpnFiles() {
			if _, ours := findOwnOpenVPN(name); ours {
				continue
			}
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
	markQuiet(out.VPNs)
	out.VPNs = sorted(out.VPNs)
	out.Needs = needsHere(out.VPNs)
	return out
}

// markQuiet finds the WireGuard connections through which nothing has come back.
// WireGuard counts as on even if its server is gone.
func markQuiet(l []VPN) {
	var devs []string
	for _, v := range l {
		if v.Kind == "WireGuard" {
			devs = append(devs, v.Devs...)
		}
	}
	if devs == nil {
		return
	}
	for _, c := range netsetup.Counters(devs) {
		if c.In == 0 && c.Out > 0 {
			for i := range l {
				l[i].Quiet = l[i].Quiet || l[i].Kind == "WireGuard" && slices.Contains(l[i].Devs, c.Name)
			}
		}
	}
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
	if o, ours := findOwnOpenVPN(name); m == "ovpn" && ours {
		return o.set(exe, on)
	}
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
	return coded(err)
}

// switchService starts or stops a service and waits until it has done so.
func switchService(name string, on bool) error {
	if !on && strings.HasPrefix(name, wgService) {
		keepDriver() // ours do it while they run
	}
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
	switch {
	case len(args) > 0 && args[0] == "zt":
		if err := findZeroTier(); err != nil {
			return err
		}
		return ztHelper(args[1:], out)
	case len(args) == 1 && args[0] == "scan":
		return scan()
	case len(args) == 1 && args[0] == "pause":
		return errors.Join(pauseTunnels(), pauseOpenVPN())
	case len(args) == 1 && args[0] == "resume":
		return errors.Join(resumeTunnels(), resumeOpenVPN())
	case len(args) == 1 && args[0] == "clear":
		return errors.Join(clearTunnels(), clearOpenVPN())
	case len(args) == 3 && (args[0] == "edit" || args[0] == "editall" || args[0] == "keys"):
		return openEditing(args[0], args[1], args[2])
	case len(args) == 2 && args[0] == "add":
		return addWireGuard(args[1])
	case len(args) == 2 && args[0] == "addovpn":
		return addOpenVPN(args[1])
	case len(args) == 2 && args[0] == "remove":
		return remove(args[1])
	case len(args) == 2 && args[0] == "removeother":
		return removeOther(args[1])
	case len(args) == 2 && args[0] == "alone":
		return endTwin(args[1])
	case len(args) == 2 && args[0] == "start":
		return startHelper(args[1])
	case len(args) == 2 && (args[0] == "share" || args[0] == "unshare"):
		m, name := split(args[1])
		if m != "wg" {
			return errUnknown
		}
		return shareHelper(name, args[0])
	case len(args) == 2 && (args[0] == "only" || args[0] == "whole"):
		m, name := split(args[1])
		if m == "ovpn" {
			return onlyOpenVPNHelper(name, args[0] == "only")
		}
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
	case m == "ovpn" && up:
		return upOpenVPN(name)
	case m == "ovpn":
		if o, ok := findOwnOpenVPN(name); ok {
			return o.end(svc.Stop)
		}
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
		return startWireGuard(name)
	}
	return errUnknown
}

// WireGuard encrypts the files in its folder whenever its own window is open.
var wireguardSuffixes = []string{".conf.dpapi", ".conf"}

// wireguardFile returns the file of a connection that can be managed here. One
// that a service has from another folder is not: see serviceFile.
func wireguardFile(name string) string {
	in := func(dir string) string {
		for _, suffix := range wireguardSuffixes {
			if f := filepath.Join(dir, name+suffix); exists(f) {
				return f
			}
		}
		return ""
	}
	if f := in(ownDir()); f != "" {
		return f
	}
	if file, there := serviceFile(name); there && !inWireGuardDir(file) {
		return ""
	}
	return in(wireguardDir())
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

// wireguardServices returns the file of each connection that has a service of
// the official program, or of another one that names them in the same way.
// Everybody may ask for this. The file can be anywhere, and the text is empty if
// the service does not tell it.
func wireguardServices() map[string]string {
	h, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT|windows.SC_MANAGER_ENUMERATE_SERVICE)
	if err != nil {
		return nil
	}
	m := mgr.Mgr{Handle: h}
	defer m.Disconnect()
	names, _ := m.ListServices()
	out := map[string]string{}
	for _, service := range names {
		if len(service) > len(wgService) && strings.EqualFold(service[:len(wgService)], wgService) {
			out[service[len(wgService):]] = tunnelFile(commandOf(h, service))
		}
	}
	return out
}

// serviceFile returns the file that the official program's service for a
// connection has, and whether there is such a service.
func serviceFile(name string) (file string, there bool) {
	if there, _ = state(wgService + name); !there {
		return "", false
	}
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return "", true
	}
	defer windows.CloseServiceHandle(m)
	return tunnelFile(commandOf(m, wgService+name)), true
}

// commandOf returns the command line of a service.
func commandOf(m windows.Handle, service string) string {
	h, err := windows.OpenService(m, windows.StringToUTF16Ptr(service), windows.SERVICE_QUERY_CONFIG)
	if err != nil {
		return ""
	}
	s := mgr.Service{Name: service, Handle: h}
	defer s.Close()
	c, err := s.Config()
	if err != nil {
		return ""
	}
	return c.BinaryPathName
}

// tunnelFile finds the file in the command line of a tunnel's service.
func tunnelFile(command string) string {
	words, err := windows.DecomposeCommandLine(command)
	if err != nil {
		return ""
	}
	for _, w := range slices.Backward(words) {
		for _, suffix := range wireguardSuffixes {
			if len(w) > len(suffix) && strings.EqualFold(w[len(w)-len(suffix):], suffix) {
				return w
			}
		}
	}
	return ""
}

func inWireGuardDir(file string) bool {
	return file != "" && strings.EqualFold(filepath.Dir(file), wireguardDir())
}

// hasName compares as Windows does.
func hasName(names []string, name string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
}

// addWireGuard copies a configuration to where only the administrator and the
// system can read it.
func addWireGuard(path string) error {
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := checkWireGuard(name, string(b)); err != nil {
		return err
	}
	if there, _ := state(wgService + name); there || wireguardFile(name) != "" {
		return fmt.Errorf("%s: %s", taken, name)
	}
	exe, err := installed()
	if err != nil {
		return err
	}
	if err := FetchDriver(exe, 90*time.Second); err != nil { // better now than when it is needed
		return err
	}
	dir := ownDir()
	if err := errors.Join(os.MkdirAll(dir, 0o700), setRights(dir, ownDirRights)); err != nil {
		return err
	}
	file := filepath.Join(dir, name+".conf")
	err = errors.Join(os.WriteFile(file, nil, 0o600), onlyAdmins(file))
	if err == nil {
		err = os.WriteFile(file, b, 0o600) // the key only after nobody else can read it
	}
	if err == nil {
		err = asSystem(name, "seal")
	}
	if err != nil {
		os.Remove(file)
	}
	return err
}

// onlyAdmins lets nobody but administrators and the system open a file or a
// folder with what comes into it.
func onlyAdmins(path string) error { return setRights(path, "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)") }

func setRights(path, rights string) error {
	sd, err := windows.SecurityDescriptorFromString(rights)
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

// isOwn reports whether a connection was added in this program. Everybody may
// ask for this.
func isOwn(id string) bool {
	m, name := split(id)
	switch m {
	case "wg":
		return nameRE.MatchString(name) && isOwned(name)
	case "ovpn":
		_, ours := findOwnOpenVPN(name)
		return ours
	}
	return false
}

// remove deletes a connection of this program, and no other: Windows does not
// ask the user about it, see elevate.Quiet.
func remove(id string) error {
	if !isOwn(id) {
		return errUnknown
	}
	m, name := split(id)
	if m == "ovpn" {
		o, ok := findOwnOpenVPN(name)
		if !ok {
			return errUnknown
		}
		return o.delete()
	}
	// The official program may have one with the same name, which stays.
	return removeWireGuard(name, ownDir())
}

// removeOther deletes a connection of another program, which cannot be made
// again from here. It has its own word so that Windows always asks the user about
// it: it must not get into the list of what is done without a question.
func removeOther(id string) error {
	m, name := split(id)
	if isOwn(id) || filepath.Base(name) != name {
		return errUnknown
	}
	if m == "ovpn" {
		for _, dir := range openvpnFolders()[1:] {
			if f := filepath.Join(dir, name+".ovpn"); exists(f) {
				return os.Remove(f)
			}
		}
		return errUnknown
	}
	if m != "wg" || !nameRE.MatchString(name) {
		return errUnknown
	}
	if wireguardFile(name) == "" { // the file, if there is one, stays with whoever made the service
		if file, _ := serviceFile(name); file == "" {
			return errUnknown
		}
		return errors.Join(switchService(wgService+name, false), deleteService(wgService+name))
	}
	if err := removeWireGuard(name, wireguardDir()); err != nil {
		return err
	}
	return scan()
}

// removeWireGuard ends a connection and deletes its files in dir.
func removeWireGuard(name, dir string) error {
	if there, _ := state(serviceOf(name)); there {
		if err := stopWireGuard(name); err != nil {
			return err
		}
	}
	if slices.Contains(registered(sharedValue), name) { // or the next one with this name would inherit it
		if err := register(sharedValue, name, false); err != nil {
			return err
		}
	}
	for _, suffix := range append([]string{onlyMark}, wireguardSuffixes...) {
		if err := os.Remove(filepath.Join(dir, name+suffix)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Import takes a file of WireGuard or OpenVPN.
func Import(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if strings.Contains(string(b), "[Interface]") {
		if err := checkWireGuard(name, string(b)); err != nil {
			return "", err
		}
		known, _ := scanned()
		if isOwned(name) || hasWireGuard() && slices.ContainsFunc(known, func(n string) bool { return strings.EqualFold(n, name) }) {
			return "", &config.Error{Code: "vpn_name_taken", Detail: name}
		}
		exe, err := Program()
		if err != nil {
			return "", err
		}
		if !netsetup.Protected(exe) {
			return "", &config.Error{Code: "not_installed"}
		}
		_, err = elevate.Run(exe, "helper", "vpn", "add", path)
		return "wg:" + name, coded(err)
	}
	_, ours := findOwnOpenVPN(name)
	if ours || exists(openvpnGUI()) && openvpnFiles()[name] != "" {
		return "", &config.Error{Code: "vpn_name_taken", Detail: name}
	}
	files, err := prepareOpenVPN(path, string(b))
	if !errors.Is(err, ovpn.ErrStore) {
		if err != nil {
			return "", err
		}
		return importOpenVPN(name, files)
	}
	// The key is on a card or among the user's certificates, which only
	// OpenVPN's own program can reach.
	if !exists(openvpnGUI()) {
		return "", &config.Error{Code: "vpn_no_app", Detail: "OpenVPN"}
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
	exe, err := Program()
	if err != nil {
		return err
	}
	m, name := split(id)
	_, ours := findOwnOpenVPN(name)
	if file := openvpnFiles()[name]; m == "ovpn" && file != "" && !ours {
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
	word := "removeother"
	if isOwn(id) {
		word = "remove"
	}
	_, err = elevate.Run(exe, "helper", "vpn", word, id)
	return err
}

// Log returns the end of an OpenVPN connection's log.
func Log(id string) ([]string, error) {
	m, name := split(id)
	if m != "ovpn" || filepath.Base(name) != name {
		return nil, nil
	}
	var b []byte
	var err error
	if o, ours := findOwnOpenVPN(name); ours {
		b, err = os.ReadFile(o.log())
	} else {
		b, err = readLog(name)
	}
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
