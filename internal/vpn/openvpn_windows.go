package vpn

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"network-mesh/internal/config"
	"network-mesh/internal/elevate"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/ovpn"
)

// OpenVPN connections that are added here need no other program either. They use
// OpenVPN's own engine, the program openvpn.exe, but not its window and not its
// installation, so a separate OpenVPN may stand beside it.
//
// The parts:
//   - openvpnBase is OpenVPN's own helper service, the only part with the rights
//     of the system. It starts engines and sets addresses, routes and names.
//   - Each connection has a service of this program without special rights, see
//     openvpnservice_windows.go. It leads the engine and passes on questions.
//     The users of this computer may start and stop it, without a confirmation.
//   - Everything lies in openvpnDir. Only the administrator can change it.

const (
	openvpnBase    = "NetworkMeshOpenVPN"
	openvpnService = "NetworkMeshOpenVPN$"
	// The name of our instance makes the names of its key and its pipe.
	openvpnInstance = "$NetworkMesh"
	openvpnKey      = `SOFTWARE\OpenVPN` + openvpnInstance
	// pauseService ends the service of a connection, which then comes back by
	// itself, unlike after svc.Stop.
	pauseService = svc.Cmd(128)

	// All that openvpnDownloads lists.
	openvpnVersion = "2.7.10-I001 dco 2.8.15 tap 9.27.0"
	noEngine       = "the parts of OpenVPN could not be downloaded"
)

// download is a file with a known checksum.
type download struct{ url, sum string }

var openvpnDownloads = map[string]map[string]download{
	"amd64": {
		"engine": {"https://swupdate.openvpn.org/community/releases/OpenVPN-2.7.10-I001-amd64.msi", "77b20c83628280422ca04d8979ff61e5871592283231b258eec63afd1e8f3bc3"},
		"dco":    {"https://github.com/OpenVPN/ovpn-dco-win/releases/download/2.8.15/ovpn-dco-win-2.8.15-amd64.zip", "a12f690000b6d9232fa929f2e8a9a3a1f07aa99f29b821aac9d36e08528d5701"},
		"tap":    {"https://github.com/OpenVPN/tap-windows6/releases/download/9.27.0/dist.win10.zip", "36e2609b7ceefedcb978ce5c48caf9e0e5af83423717c4e2e3c1d7ebca8f62a5"},
	},
	"arm64": {
		"engine": {"https://swupdate.openvpn.org/community/releases/OpenVPN-2.7.10-I001-arm64.msi", "07c8aa83d9c0d682b23ec4e5b3e3aa1ca71759b17eef54ea786b21ba95131926"},
		"dco":    {"https://github.com/OpenVPN/ovpn-dco-win/releases/download/2.8.15/ovpn-dco-win-2.8.15-arm64.zip", "9744d199718814ff39696d3cfb93bfe041fccd0ffcb8e996cf772ab90f725ee0"},
		"tap":    {"https://github.com/OpenVPN/tap-windows6/releases/download/9.27.0/dist.win10.zip", "36e2609b7ceefedcb978ce5c48caf9e0e5af83423717c4e2e3c1d7ebca8f62a5"},
	},
}

func openvpnDir(path ...string) string {
	return programFiles(append([]string{"Network_Mesh", "OpenVPN"}, path...)...)
}

func openvpnExe() string { return openvpnDir("engine", "bin", "openvpn.exe") }

// ownOpenVPN is a connection of this program. Everybody can read this much.
type ownOpenVPN struct {
	Name string `json:"name"`
	Only bool   `json:"only,omitempty"`
	key  string
}

func (o ownOpenVPN) service() string { return openvpnService + o.key }

func (o ownOpenVPN) dir(name ...string) string {
	return openvpnDir(append([]string{"nets", o.key}, name...)...)
}

func (o ownOpenVPN) log() string { return openvpnDir("logs", o.key, "log.txt") }

// keyOfName makes a name for the service and the folders. The name of a
// connection is that of its file, which may be anything.
func keyOfName(name string) string {
	if nameRE.MatchString(name) && len(name) <= 60 && filepath.IsLocal(name) && !strings.HasSuffix(name, ".") {
		return name
	}
	sum := sha256.Sum256([]byte(strings.ToLower(name)))
	return "n-" + hex.EncodeToString(sum[:8])
}

func ownOpenVPNs() (out []ownOpenVPN) {
	files, _ := filepath.Glob(openvpnDir("list", "*.json"))
	for _, f := range files {
		o := ownOpenVPN{key: strings.TrimSuffix(filepath.Base(f), ".json")}
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &o) == nil && nameRE.MatchString(o.key) && o.Name != "" {
			out = append(out, o)
		}
	}
	return out
}

func findOwnOpenVPN(name string) (ownOpenVPN, bool) {
	l := ownOpenVPNs()
	i := slices.IndexFunc(l, func(o ownOpenVPN) bool { return strings.EqualFold(o.Name, name) })
	if i < 0 {
		return ownOpenVPN{}, false
	}
	return l[i], true
}

func (o ownOpenVPN) save() error {
	b, err := json.Marshal(o)
	if err != nil {
		return err
	}
	return writeWhole(openvpnDir("list", o.key+".json"), b)
}

// writeWhole replaces a file only when the new one is complete.
func writeWhole(path string, b []byte) error {
	next := path + ".new"
	defer os.Remove(next)
	if err := os.WriteFile(next, b, 0o600); err != nil {
		return err
	}
	return os.Rename(next, path)
}

// vpn is what the list shows.
func (o ownOpenVPN) vpn() VPN {
	v := VPN{ID: "ovpn:" + o.Name, Kind: "OpenVPN", Name: o.Name, Edit: true, Ask: true, Remove: true, CanOnly: true, Only: o.Only, Auto: "no"}
	if _, runs := state(o.service()); !runs {
		return v
	}
	v.Auto = "yes" // it returns to what it was
	a, err := o.ask(openvpnOrder{Do: "status"})
	if err != nil {
		v.Wait = "START"
		return v
	}
	v.On, v.Asks, v.Saved = a.Status.On, a.Status.Question, a.Saved
	switch {
	case a.Status.Error != "": // it is about to end
		v.Auto = "no"
	case v.On:
		if b, err := os.ReadFile(o.log()); err == nil {
			if dev := ovpn.Device(string(b)); dev != "" {
				v.Devs = []string{dev}
			}
		}
	default:
		if v.Wait = a.Status.Phase; v.Wait == "" {
			v.Wait = "START"
		}
	}
	return v
}

// prepareOpenVPN reads a file with all that belongs to it.
func prepareOpenVPN(file, text string) (ovpn.Files, error) {
	f, err := ovpn.Prepare(text, func(name string) ([]byte, error) {
		if !filepath.IsAbs(name) {
			name = filepath.Join(filepath.Dir(file), name)
		}
		b, err := os.ReadFile(name)
		if errors.Is(err, os.ErrNotExist) { // a full path often is that of another computer
			b, err = os.ReadFile(filepath.Join(filepath.Dir(file), filepath.Base(name)))
		}
		if errors.Is(err, os.ErrNotExist) {
			return nil, &ovpn.MissingError{Name: filepath.Base(name)}
		}
		return b, err
	})
	var missing *ovpn.MissingError
	switch {
	case errors.As(err, &missing):
		return f, &config.Error{Code: "vpn_part", Detail: missing.Name}
	case errors.Is(err, ovpn.ErrServer):
		return f, &config.Error{Code: "vpn_server_file"}
	case err != nil && !errors.Is(err, ovpn.ErrStore):
		return f, &config.Error{Code: "vpn_ovpn_file", Detail: err.Error()}
	}
	return f, err
}

// openvpnBundle goes from the user's part to the administrator's part.
type openvpnBundle struct {
	Name  string     `json:"name"`
	Files ovpn.Files `json:"files"`
}

func importOpenVPN(name string, f ovpn.Files) (string, error) {
	exe, err := Program()
	if err != nil {
		return "", err
	}
	if !netsetup.Protected(exe) {
		return "", &config.Error{Code: "not_installed"}
	}
	b, err := json.Marshal(openvpnBundle{name, f})
	if err != nil {
		return "", err
	}
	t, err := os.CreateTemp("", "network-mesh-")
	if err != nil {
		return "", err
	}
	defer os.Remove(t.Name())
	_, err = t.Write(b)
	if err = errors.Join(err, t.Close()); err != nil {
		return "", err
	}
	_, err = elevate.Run(exe, "helper", "vpn", "addovpn", t.Name())
	return "ovpn:" + name, coded(err)
}

// addOpenVPN is the administrator's part. It trusts nothing in the bundle.
func addOpenVPN(bundle string) error {
	b, err := os.ReadFile(bundle)
	if err != nil {
		return err
	}
	var in openvpnBundle
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	if in.Name == "" || len(in.Name) > 200 || strings.ContainsFunc(in.Name, func(r rune) bool { return r < ' ' || strings.ContainsRune(`\/:*?"<>|`, r) }) {
		return &config.Error{Code: "bad_vpn_name", Detail: in.Name}
	}
	if err := in.Files.Check(); err != nil {
		return err
	}
	o := ownOpenVPN{Name: in.Name, key: keyOfName(in.Name)}
	if _, there := findOwnOpenVPN(in.Name); there {
		return fmt.Errorf("%s: %s", taken, in.Name)
	}
	if err := provideOpenVPN(false); err != nil {
		return err
	}
	err = o.create(in.Files)
	if err != nil {
		return errors.Join(err, o.delete())
	}
	return nil
}

func (o ownOpenVPN) create(f ovpn.Files) error {
	if err := o.ensureService(); err != nil {
		return err
	}
	if err := o.folders(); err != nil {
		return err
	}
	for name, b := range f.Parts {
		if err := os.WriteFile(o.dir(name), b, 0o600); err != nil {
			return err
		}
	}
	if err := o.writeConf(f.Conf); err != nil {
		return err
	}
	if f.Login != (ovpn.Login{}) {
		if err := saveLogin(o.dir("state", "login"), f.Login); err != nil {
			return err
		}
	}
	return o.save()
}

// Files of a connection may have any name but these.
const (
	openvpnConf = "Network_Mesh connection.ovpn"
	openvpnOld  = "Network_Mesh connection to an old server.ovpn"
)

func (o ownOpenVPN) writeConf(conf string) error {
	return errors.Join(writeWhole(o.dir(openvpnConf), []byte(conf)),
		writeWhole(o.dir(openvpnOld), []byte(ovpn.Old(conf, openvpnDir("engine", "ssl", "modules", "legacy.dll")))))
}

// folders makes the folders of a connection. The service can read the settings
// and change nothing but its state and its log.
func (o ownOpenVPN) folders() error {
	sid, _, _, err := windows.LookupSID("", `NT SERVICE\`+o.service())
	if err != nil {
		return err
	}
	const admins = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	for _, d := range []struct{ path, more string }{
		{o.dir(), "(A;OICI;0x1200a9;;;" + sid.String() + ")"},
		{o.dir("state"), "(A;OICI;0x1301bf;;;" + sid.String() + ")"},
		{filepath.Dir(o.log()), "(A;OICI;0x1301bf;;;" + sid.String() + ")(A;OICI;0x1200a9;;;BU)"},
	} {
		if err := errors.Join(os.MkdirAll(d.path, 0o700), setRights(d.path, admins+d.more)); err != nil {
			return err
		}
	}
	return nil
}

// ensureService registers the service of a connection. The account is one that
// can do little. The service has a name of its own among the groups of the
// account, which opens its folders.
func (o ownOpenVPN) ensureService() error {
	exe, err := installed()
	if err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(o.service())
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		s, err = m.CreateService(o.service(), exe, mgr.Config{
			DisplayName:      "Network_Mesh OpenVPN: " + o.Name,
			Description:      "Keeps the OpenVPN network " + o.Name + " of Network_Mesh connected",
			StartType:        mgr.StartAutomatic, // it ends at once if the connection was off
			ErrorControl:     mgr.ErrorNormal,
			Dependencies:     []string{openvpnBase},
			ServiceStartName: `NT AUTHORITY\LocalService`,
			SidType:          windows.SERVICE_SID_TYPE_UNRESTRICTED,
		}, "vpnlead", o.key)
	}
	if err != nil {
		return err
	}
	defer s.Close()
	s.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 5 * time.Second}}, 600)
	// The people at this computer may see it, start it and stop it.
	sd, err := windows.SecurityDescriptorFromString("D:(A;;CCLCSWRPWPDTLOCRRC;;;SY)(A;;CCDCLCSWRPWPDTLOCRSDRCWDWO;;;BA)(A;;CCLCSWRPWPLOCRRC;;;IU)(A;;CCLCSWLOCRRC;;;SU)")
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetSecurityInfo(s.Handle, windows.SE_SERVICE, windows.DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

// delete removes a connection. Its log goes too.
func (o ownOpenVPN) delete() error {
	return errors.Join(o.end(svc.Stop), deleteService(o.service()), os.RemoveAll(o.dir()), os.RemoveAll(filepath.Dir(o.log())), os.RemoveAll(openvpnDir("list", o.key+".json")))
}

// openService opens the service with as few rights as a user has.
func (o ownOpenVPN) openService(access uint32) (*mgr.Service, error) {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return nil, err
	}
	defer windows.CloseServiceHandle(m)
	h, err := windows.OpenService(m, windows.StringToUTF16Ptr(o.service()), access|windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return nil, err
	}
	return &mgr.Service{Name: o.service(), Handle: h}, nil
}

// end stops the service. It says goodbye to the server first.
func (o ownOpenVPN) end(how svc.Cmd) error {
	access := uint32(windows.SERVICE_STOP)
	if how != svc.Stop {
		access = windows.SERVICE_USER_DEFINED_CONTROL
	}
	s, err := o.openService(access)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	} else if err != nil {
		return err
	}
	defer s.Close()
	for i := range 160 {
		st, err := s.Query()
		if err != nil || st.State == svc.Stopped {
			return err
		}
		if st.State == svc.Running && i%8 == 0 {
			if _, err := s.Control(how); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) && !errors.Is(err, windows.ERROR_SERVICE_CANNOT_ACCEPT_CTRL) {
				return err
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	return windows.ERROR_TIMEOUT
}

// begin starts the service. Without mark it only comes up if it was on.
func (o ownOpenVPN) begin(mark bool) error {
	s, err := o.openService(windows.SERVICE_START)
	if err != nil {
		return err
	}
	defer s.Close()
	var args []string
	if mark {
		args = []string{"on"}
	}
	if err := s.Start(args...); !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return err
	}
	return nil
}

// set turns a connection on or off. It needs the administrator only if
// something is missing.
func (o ownOpenVPN) set(exe string, on bool) error {
	id := "ovpn:" + o.Name
	if !on {
		if err := o.end(svc.Stop); err != nil {
			_, err = elevate.Run(exe, "helper", "vpn", "down", id)
			return err
		}
		return nil
	}
	if a, err := o.ask(openvpnOrder{Do: "status"}); err == nil && a.Status.Error != "" {
		o.end(svc.Stop) // it lingers to tell what was wrong
	}
	repair := func() error {
		_, err := elevate.Run(exe, "helper", "vpn", "up", id)
		return coded(err)
	}
	if !openvpnReady() || o.begin(true) != nil {
		if err := repair(); err != nil {
			return err
		}
		repair = nil // it has done all it can
	}
	return o.outcome(repair)
}

// upOpenVPN is the administrator's part of set. It repairs what is missing.
func upOpenVPN(name string) error {
	o, ok := findOwnOpenVPN(name)
	if !ok {
		return errUnknown
	}
	if err := provideOpenVPN(true); err != nil {
		return err
	}
	if err := errors.Join(o.ensureService(), o.folders()); err != nil {
		return err
	}
	return o.begin(true)
}

func onlyOpenVPNHelper(name string, on bool) error {
	o, ok := findOwnOpenVPN(name)
	if !ok {
		return errUnknown
	}
	b, err := os.ReadFile(o.dir(openvpnConf))
	if err != nil {
		return err
	}
	if err := o.writeConf(onlyOpenVPN(string(b), on)); err != nil {
		return err
	}
	o.Only = on
	if err := o.save(); err != nil {
		return err
	}
	if !o.on() {
		return nil
	}
	return errors.Join(o.end(pauseService), o.begin(false))
}

// eachOpenVPN does something with all connections of this program.
func eachOpenVPN(do func(ownOpenVPN) error) (err error) {
	for _, o := range ownOpenVPNs() {
		err = errors.Join(err, do(o))
	}
	return err
}

func pauseOpenVPN() error {
	return eachOpenVPN(func(o ownOpenVPN) error { return o.end(pauseService) })
}

// resumeOpenVPN brings them back after an update of this program, which may
// bring a newer engine. If that cannot be had now, the old one has to do.
func resumeOpenVPN() error {
	if len(ownOpenVPNs()) == 0 {
		return nil
	}
	if !openvpnReady() {
		if err := provideOpenVPN(false); err != nil {
			if !exists(openvpnExe()) {
				return err
			}
			log.Printf("the engine of OpenVPN stays as it is: %v", err)
		}
	}
	return eachOpenVPN(func(o ownOpenVPN) error {
		if there, _ := state(o.service()); !there {
			return nil // it was added before an uninstallation
		}
		return o.begin(false)
	})
}

// clearOpenVPN removes all but the settings of the connections.
func clearOpenVPN() error {
	err := errors.Join(pauseOpenVPN(), eachOpenVPN(func(o ownOpenVPN) error { return deleteService(o.service()) }))
	if there, _ := state(openvpnBase); there {
		err = errors.Join(err, stopped(openvpnBase), deleteService(openvpnBase))
	}
	if k, kerr := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\OpenVPN`, registry.QUERY_VALUE|registry.WOW64_64KEY); kerr == nil {
		k.Close() // the adapters may be those of the separate program
	} else {
		dropAdapters()
	}
	if kerr := registry.DeleteKey(registry.LOCAL_MACHINE, openvpnKey); !errors.Is(kerr, registry.ErrNotExist) {
		err = errors.Join(err, kerr)
	}
	return errors.Join(err, os.RemoveAll(openvpnDir("engine")), os.RemoveAll(openvpnDir("logs")))
}

func stopped(service string) error {
	if _, on := state(service); !on {
		return nil
	}
	return switchService(service, false)
}

// dropAdapters removes the adapters that OpenVPN makes when it needs one.
func dropAdapters() {
	tapctl := openvpnDir("engine", "bin", "tapctl.exe")
	for _, hwid := range []string{"ovpn-dco", `root\tap0901`} {
		out, err := system(tapctl, "list", "--hwid", hwid)
		if err != nil {
			continue
		}
		for l := range strings.Lines(out) {
			// Other programs use such adapters too, under names of their own.
			if guid, name, _ := strings.Cut(strings.TrimSpace(l), "\t"); strings.HasPrefix(name, "OpenVPN ") {
				run(tapctl, "delete", guid)
			}
		}
	}
}

func openvpnReady() bool {
	b, err := os.ReadFile(openvpnDir("engine", "version"))
	there, _ := state(openvpnBase)
	return err == nil && string(b) == openvpnVersion && exists(openvpnExe()) && there
}

// nativeArch is that of the computer. A computer with an ARM processor runs this
// program too, but needs drivers of its own.
func nativeArch() string {
	var process, native uint16
	if windows.IsWow64Process2(windows.CurrentProcess(), &process, &native) == nil && native == 0xaa64 { // IMAGE_FILE_MACHINE_ARM64
		return "arm64"
	}
	return runtime.GOARCH
}

func system32(name string) string {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		dir = `C:\Windows\System32`
	}
	return filepath.Join(dir, name)
}

// provideOpenVPN gets OpenVPN's engine and its drivers. With again it also
// repairs what looks complete.
func provideOpenVPN(again bool) error {
	if _, err := installed(); err != nil {
		return err
	}
	const all = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	for _, d := range []struct{ path, rights string }{
		{openvpnDir(), all + "(A;;0x1200a9;;;BU)"},
		{openvpnDir("list"), all + "(A;OICI;0x1200a9;;;BU)"},
		{openvpnDir("logs"), all + "(A;;0x1200a9;;;BU)"},
		{openvpnDir("nets"), all},
	} {
		if err := errors.Join(os.MkdirAll(d.path, 0o700), setRights(d.path, d.rights)); err != nil {
			return err
		}
	}
	had, err := os.ReadFile(openvpnDir("engine", "version"))
	if err != nil || string(had) != openvpnVersion || !exists(openvpnExe()) {
		if err := fetchOpenVPN(); err != nil {
			return fmt.Errorf("%s: %w", noEngine, err)
		}
		again = true
	}
	if again {
		if err := installDrivers(); err != nil {
			return err
		}
	}
	return ensureBase()
}

// fetchOpenVPN takes the engine out of OpenVPN's own installation file, which is
// not run, and the drivers from where OpenVPN publishes them.
func fetchOpenVPN() error {
	files := openvpnDownloads[nativeArch()]
	next := openvpnDir("next")
	if err := errors.Join(os.RemoveAll(next), os.MkdirAll(filepath.Join(next, "msi"), 0o700)); err != nil {
		return err
	}
	defer os.RemoveAll(next)
	for name, d := range files {
		b, err := netsetup.Download(d.url, d.sum)
		if err != nil {
			return err
		}
		if name == "engine" {
			err = os.WriteFile(filepath.Join(next, "o.msi"), b, 0o600)
		} else {
			err = unpackDriver(b, name, filepath.Join(next, "drivers", name))
		}
		if err != nil {
			return err
		}
	}
	if err := unpackInstaller(filepath.Join(next, "o.msi"), filepath.Join(next, "msi")); err != nil {
		return err
	}
	from := filepath.Join(next, "msi", "OpenVPN")
	to := filepath.Join(next, "engine")
	if err := os.Mkdir(to, 0o700); err != nil {
		return err
	}
	for _, name := range []string{"bin", "ssl", "license.txt"} {
		if err := os.Rename(filepath.Join(from, name), filepath.Join(to, name)); err != nil {
			return err
		}
	}
	if err := errors.Join(os.Rename(filepath.Join(next, "drivers"), filepath.Join(to, "drivers")),
		os.WriteFile(filepath.Join(to, "version"), []byte(openvpnVersion), 0o600),
		setRights(to, "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;BU)")); err != nil {
		return err
	}
	// Windows does not replace a program that runs.
	if err := errors.Join(pauseOpenVPN(), stopped(openvpnBase)); err != nil {
		return err
	}
	last := openvpnDir("engine")
	var err error
	for range 20 { // a virus scanner may still look at it
		if err = errors.Join(os.RemoveAll(last), os.Rename(to, last)); err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	return err
}

// unpackInstaller only takes the files out of an installer. Windows wants the
// quotes around the folder alone: with any others it shows its help in a window
// that nobody sees, and waits.
func unpackInstaller(file, dir string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, system32("msiexec.exe"))
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CmdLine: `msiexec /a "` + file + `" /qn TARGETDIR="` + dir + `"`}
	if err := c.Run(); err != nil {
		return fmt.Errorf("the installer of OpenVPN: %w", err)
	}
	return nil
}

// unpackDriver takes the files for this Windows out of an archive of drivers.
func unpackDriver(b []byte, name, to string) error {
	folder := "dist.win10/" + nativeArch()
	if name == "dco" {
		folder = "win10"
		if windows.RtlGetVersion().BuildNumber >= 22000 {
			folder = "win11"
		}
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(to, 0o700); err != nil {
		return err
	}
	found := false
	for _, f := range z.File {
		full := path.Clean(strings.ReplaceAll(f.Name, `\`, "/"))
		if dir := path.Dir(full); f.FileInfo().IsDir() || dir != folder && !strings.HasSuffix(dir, "/"+folder) {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(r, 8<<20))
		r.Close()
		if err == nil {
			err = os.WriteFile(filepath.Join(to, path.Base(full)), b, 0o600)
		}
		if err != nil {
			return err
		}
		found = found || strings.HasSuffix(full, ".inf")
	}
	if !found {
		return fmt.Errorf("no driver for %s in the archive %s", folder, name)
	}
	return nil
}

// installDrivers gives the drivers to Windows. The fast one only counts as
// there once it has an adapter.
func installDrivers() error {
	infs, _ := filepath.Glob(openvpnDir("engine", "drivers", "*", "*.inf"))
	for _, inf := range infs {
		if out, err := system(system32("pnputil.exe"), "/add-driver", inf); err != nil && !strings.Contains(err.Error(), "exit status 259") && !strings.Contains(err.Error(), "exit status 3010") {
			return fmt.Errorf("%w %s", err, out)
		}
	}
	tapctl := openvpnDir("engine", "bin", "tapctl.exe")
	if out, err := system(tapctl, "list", "--hwid", "ovpn-dco"); err != nil || strings.TrimSpace(out) == "" {
		if err := run(tapctl, "create", "--hwid", "ovpn-dco"); err != nil {
			log.Printf("the fast driver of OpenVPN: %v", err) // the other one works too
		}
	}
	return nil
}

// ensureBase registers and starts OpenVPN's helper service.
func ensureBase() error {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, openvpnKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	for name, value := range map[string]string{
		"": openvpnDir("engine"), "exe_path": openvpnExe(), "bin_dir": openvpnDir("engine", "bin"), "config_dir": openvpnDir("nets"), "log_dir": openvpnDir("logs"),
	} {
		if err := k.SetStringValue(name, value); err != nil {
			return err
		}
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(openvpnBase)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		s, err = m.CreateService(openvpnBase, openvpnDir("engine", "bin", "openvpnserv.exe"), mgr.Config{
			DisplayName:  "Network_Mesh OpenVPN",
			Description:  "Sets up the adapters and routes of the OpenVPN networks of Network_Mesh",
			StartType:    mgr.StartAutomatic,
			ErrorControl: mgr.ErrorNormal,
			Dependencies: []string{"Nsi", "TcpIp", "Dhcp"},
		}, "-instance", "interactive", openvpnInstance)
	}
	if err != nil {
		return err
	}
	defer s.Close()
	s.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 2 * time.Second}}, 600)
	if _, on := state(openvpnBase); on {
		return nil
	}
	return switchService(openvpnBase, true)
}

// The rest is for changing the settings, see editing.

type openvpnText struct {
	Conf  string     `json:"conf"`
	Login ovpn.Login `json:"login"`
}

func (o ownOpenVPN) read() (string, error) {
	conf, err := os.ReadFile(o.dir(openvpnConf))
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(openvpnText{string(conf), loadLogin(o.dir("state", "login"))})
	return string(b), err
}

func (o ownOpenVPN) write(text string) error {
	var t openvpnText
	if err := json.Unmarshal([]byte(text), &t); err != nil {
		return err
	}
	return errors.Join(o.writeConf(t.Conf), saveLogin(o.dir("state", "login"), t.Login))
}

func (o ownOpenVPN) settings(text string) (Settings, error) {
	var t openvpnText
	if err := json.Unmarshal([]byte(text), &t); err != nil {
		return Settings{}, err
	}
	return openvpnSettings(o.Name, t.Conf, t.Login), nil
}

func (o ownOpenVPN) change(text string, s Settings) (string, error) {
	var t openvpnText
	if err := json.Unmarshal([]byte(text), &t); err != nil {
		return "", err
	}
	conf, login, err := openvpnChanged(o.Name, t.Conf, t.Login, s, func(file string) bool { return exists(o.dir(file)) })
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(openvpnText{conf, login})
	return string(b), err
}

func (o ownOpenVPN) keep(text, now string) string {
	var was, is openvpnText
	if json.Unmarshal([]byte(text), &was) != nil || json.Unmarshal([]byte(now), &is) != nil {
		return text
	}
	was.Conf = onlyOpenVPN(was.Conf, isOnlyOpenVPN(is.Conf))
	b, err := json.Marshal(was)
	if err != nil {
		return text
	}
	return string(b)
}

func (o ownOpenVPN) on() bool { _, on := state(o.service()); return on }

// restart has a running connection read its settings again.
func (o ownOpenVPN) restart() error {
	if err := o.end(pauseService); err != nil {
		return err
	}
	return o.start()
}

func (o ownOpenVPN) start() error {
	if err := o.begin(true); err != nil {
		return err
	}
	return o.outcome(nil)
}
