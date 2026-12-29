package vpn

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"golang.zx2c4.com/wireguard/windows/conf"
	"golang.zx2c4.com/wireguard/windows/conf/dpapi"
	"golang.zx2c4.com/wireguard/windows/services"
	"golang.zx2c4.com/wireguard/windows/tunnel"

	"network-mesh/internal/config"
	"network-mesh/internal/elevate"
	"network-mesh/internal/netsetup"
)

// WireGuard connections that are added here need no other program. Each has a
// service of its own, in which this program runs WireGuard's own library. What
// somebody has in the official program stays there and runs there.

const (
	ownService  = "NetworkMeshWireGuard$"
	editService = "NetworkMeshEdit$"

	// The signed driver, in the version that belongs to the library in go.mod.
	// Its checksum is in the library's build.bat.
	driverURL = "https://download.wireguard.com/wireguard-nt/wireguard-nt-1.1.zip"
	driverSum = "dceb30a9bc4be48cce0f74160fc88a585a2c2627366e8f846fc6658f9038dace"
)

// Errors of the administrator's part arrive as text. These words in it lead
// back to a message that the user understands.
const (
	noDriver = "the WireGuard driver could not be downloaded"
	noServer = "the name of the server was not found"
	taken    = "there is a network with this name already"

	fell      = "the other VPN did not turn on again"
	bothWhole = "another WireGuard network has the whole internet"
	portTaken = "another program uses the port of this network"
)

const sameAddress = "another VPN has the address of this one"

var errSameAddress = errors.New(sameAddress)

func coded(err error) error {
	switch {
	case err == nil:
		return nil
	case strings.Contains(err.Error(), noDriver):
		return &config.Error{Code: "vpn_driver"}
	case strings.Contains(err.Error(), noEngine):
		return &config.Error{Code: "vpn_engine"}
	case strings.Contains(err.Error(), noServer):
		return &config.Error{Code: "vpn_no_server"}
	case strings.Contains(err.Error(), fell):
		_, name, _ := strings.Cut(err.Error(), fell+": ")
		name, _, _ = strings.Cut(name, ":")
		return &config.Error{Code: "vpn_fell", Detail: name}
	case strings.Contains(err.Error(), bothWhole):
		_, name, _ := strings.Cut(err.Error(), bothWhole+": ")
		return &config.Error{Code: "vpn_both", Detail: "wg:" + name}
	case strings.Contains(err.Error(), sameAddress):
		return &config.Error{Code: "vpn_same_address"}
	case strings.Contains(err.Error(), portTaken):
		return &config.Error{Code: "vpn_port_used"}
	case strings.Contains(err.Error(), taken):
		_, name, _ := strings.Cut(err.Error(), taken+": ")
		return &config.Error{Code: "vpn_name_taken", Detail: name}
	}
	return err
}

// ownDir holds the connections of this program. Everybody may see their names,
// but only administrators and the system what is in them. It outlives an
// uninstallation, as all other settings do.
func ownDir() string { return programFiles("Network_Mesh", "WireGuard") }

const ownDirRights = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;;0x1200a9;;;BU)"

// onlyMark stands beside a connection that is left to chosen programs, because
// its file can be read by nobody who asks.
const onlyMark = ".only"

// owned lists the connections in ownDir, and those of them with an onlyMark.
func owned() (names, only []string) {
	files, _ := os.ReadDir(ownDir())
	for _, f := range files {
		for _, suffix := range wireguardSuffixes {
			if n, ok := strings.CutSuffix(f.Name(), suffix); ok && nameRE.MatchString(n) && !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
		if n, ok := strings.CutSuffix(f.Name(), onlyMark); ok {
			only = append(only, n)
		}
	}
	return names, only
}

func isOwned(name string) bool {
	names, _ := owned()
	return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
}

// serviceOf is the service that runs a connection.
func serviceOf(name string) string {
	if isOwned(name) {
		return ownService + name
	}
	return wgService + name
}

// twin reports whether a service of another program runs a connection with the
// same name as one of ours. Without a file, the service is not one that somebody
// has made from the same settings.
func twin(name string) bool {
	_, on := state(wgService + name)
	if !on {
		return false
	}
	file, _ := serviceFile(name)
	return file != ""
}

// EndTwin removes that service. Its file stays. Two with the same key would take
// the answers of the server from each other.
func EndTwin(exe, id string) error {
	_, err := elevate.Run(exe, "helper", "vpn", "alone", id)
	return coded(err)
}

func endTwin(id string) error {
	m, name := split(id)
	if m != "wg" || !nameRE.MatchString(name) || !isOwned(name) {
		return errUnknown
	}
	if twin(name) {
		if err := errors.Join(switchService(wgService+name, false), deleteService(wgService+name)); err != nil {
			return err
		}
	}
	if _, on := state(ownService + name); !on {
		return nil
	}
	return restartWireGuard(name) // it may have started without its address
}

func hasWireGuard() bool { return exists(programFiles("WireGuard", "wireguard.exe")) }

// startWireGuard turns a connection on, now and at each start of the computer.
func startWireGuard(name string) error {
	if wireguardFile(name) == "" { // only its service knows where the file is
		return beginService(wgService + name)
	}
	if err := arrange(name); err != nil {
		return err
	}
	if err := installWireGuard(name); err != nil {
		if errors.Is(err, windows.ERROR_OBJECT_ALREADY_EXISTS) { // of no VPN that a cell helps with
			return errSameAddress
		}
		return err
	}
	return makeWay(name)
}

func installWireGuard(name string) error {
	file := wireguardFile(name)
	if !isOwned(name) {
		return run(programFiles("WireGuard", "wireguard.exe"), "/installtunnelservice", file)
	}
	exe, err := installed()
	if err != nil {
		return err
	}
	if err := FetchDriver(exe, 90*time.Second); err != nil {
		return err
	}
	// Two of them may clash. The driver for that comes while there is internet: a
	// VPN that is on may have none.
	if names, _ := owned(); len(names) > 1 {
		if err := netsetup.FetchWintun(exe, 30*time.Second); err != nil {
			log.Print(err) // if it is needed, the service tries again
		}
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(ownService + name)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		s, err = m.CreateService(ownService+name, exe, mgr.Config{
			DisplayName:  "Network_Mesh WireGuard: " + name,
			Description:  "Keeps the WireGuard network " + name + " of Network_Mesh connected",
			StartType:    mgr.StartAutomatic,
			ErrorControl: mgr.ErrorNormal,
			Dependencies: []string{"Nsi", "TcpIp"},
			// The library's rules for the firewall let only this account through.
			SidType: windows.SERVICE_SID_TYPE_UNRESTRICTED,
		}, "vpntunnel", name)
	}
	if err != nil {
		return err
	}
	defer s.Close()
	if err := begin(s); err != nil {
		if err.Error() == bothWhole {
			err = fmt.Errorf("%w: %s", err, otherWhole(name))
		}
		// Or it would count as turned on, and try again with each start.
		return errors.Join(err, s.Delete())
	}
	return nil
}

// starter is the part of a service that begin needs.
type starter interface {
	Start(args ...string) error
	Query() (svc.Status, error)
}

// notYet are the ends of a tunnel that comes right after another has ended. Its
// address may still be taken, or Windows is not done with the old adapter: then
// the service ends with one of the other two, seen in Windows Server 2025 in a
// few of a hundred starts. Without the driver (see cell) it can get an adapter
// that never takes routes, seen once: another one is needed.
var notYet = []error{windows.ERROR_OBJECT_ALREADY_EXISTS, windows.ERROR_BAD_LENGTH, windows.ERROR_FILE_NOT_FOUND, windows.ERROR_NOT_FOUND}

// begin starts a tunnel and waits until it is there.
func begin(s starter) error {
	start := time.Now()
	err := beginOnce(s)
	for try := 0; try < 5 && time.Since(start) < 40*time.Second && slices.ContainsFunc(notYet, func(e error) bool { return errors.Is(err, e) }); try++ {
		time.Sleep(time.Second)
		err = beginOnce(s)
	}
	return err
}

func beginOnce(s starter) error {
	if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return err
	}
	ran := 0
	for range 240 { // the first time, Windows installs the driver
		st, err := s.Query()
		if err != nil {
			return err
		}
		switch st.State {
		case svc.Running:
			// WireGuard says so as soon as IPv4 or IPv6 is ready, and ends if the
			// other then fails.
			if ran++; ran > 4 {
				return nil
			}
		case svc.Stopped:
			if code := services.Error(st.ServiceSpecificExitCode); st.Win32ExitCode == uint32(windows.ERROR_SERVICE_SPECIFIC_ERROR) {
				switch code {
				case services.ErrorDNSLookup:
					return errors.New(noServer)
				case exitBoth:
					return errors.New(bothWhole)
				}
				return fmt.Errorf("WireGuard: %w", code)
			}
			if st.Win32ExitCode == uint32(windows.ERROR_SHARING_VIOLATION) {
				return errors.New(portTaken)
			}
			return fmt.Errorf("WireGuard: %w", windows.Errno(st.Win32ExitCode))
		}
		time.Sleep(250 * time.Millisecond)
	}
	return windows.ERROR_TIMEOUT
}

// stopWireGuard turns a connection off. WireGuard only marks its service as
// deleted if that cannot stop at the moment, and then the connection stays on.
func stopWireGuard(name string) error {
	if err := switchService(serviceOf(name), false); err != nil {
		return err
	}
	if wireguardFile(name) == "" {
		return nil // without its service, nothing could turn it on again
	}
	if !isOwned(name) {
		return run(programFiles("WireGuard", "wireguard.exe"), "/uninstalltunnelservice", name)
	}
	return deleteService(ownService + name)
}

func restartWireGuard(name string) error {
	if err := stopWireGuard(name); err != nil {
		return err
	}
	awaitGone(serviceOf(name))
	return startWireGuard(name)
}

func deleteService(name string) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(name)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	} else if err != nil {
		return err
	}
	defer s.Close()
	if err := s.Delete(); !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
		return err
	}
	return nil
}

// awaitGone waits until Windows has removed a service, which it does a little
// later.
func awaitGone(name string) {
	for range 40 {
		if there, _ := state(name); !there {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// installed returns the path of this program if only administrators can change
// it. No other may run with the rights of the system.
func installed() (string, error) {
	exe, err := os.Executable()
	if err == nil && !netsetup.Protected(exe) {
		err = netsetup.ErrNotInstalled
	}
	return exe, err
}

// FetchDriver gets the driver of WireGuard, unless it is there. exe is this
// program in its protected folder. Tunnels that run on an older one start again:
// Windows keeps one driver for all, so beside them no other tunnel could start.
// wait is the limit for the download only.
func FetchDriver(exe string, wait time.Duration) error {
	sum := filepath.Join(filepath.Dir(exe), "wireguard.dll.sum")
	before, had := os.ReadFile(sum)
	err := netsetup.FetchDriver(filepath.Join(filepath.Dir(exe), "wireguard.dll"), driverURL, driverSum, "wireguard-nt/bin/%s/wireguard.dll", wait)
	if err != nil {
		err = fmt.Errorf("%s: %w", noDriver, err)
	}
	if now, there := os.ReadFile(sum); had != nil || there != nil || bytes.Equal(before, now) {
		return err
	}
	if err := restartTunnels(); err != nil {
		log.Print(err) // the driver is there all the same
	}
	return err
}

// restartTunnels starts all running tunnels again, once all of them are off.
func restartTunnels() error {
	var on []string
	err := eachService(ownService, func(name string) error {
		if _, runs := state(name); !runs {
			return nil
		}
		on = append(on, name)
		return switchService(name, false)
	})
	err = errors.Join(err, releaseDriver()) // the first tunnel takes it again
	for _, name := range on {
		err = errors.Join(err, beginService(name))
	}
	return err
}

func beginService(name string) error {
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
	return begin(s)
}

// RunTunnel is the service of one connection.
func RunTunnel(name string) error {
	if !nameRE.MatchString(name) || !isOwned(name) {
		return errUnknown
	}
	conf.PresetRootDirectory(ownDir())
	removeLeftovers(name)
	opened := slices.Contains(registered(openedValue), name)
	// If the settings cannot be read, the library says so.
	if text, err := readWireGuard(name); err == nil {
		if c, err := conf.FromWgQuick(text, name); err == nil {
			c.DeduplicateNetworkEntries()
			if takesAll(c) && otherWhole(name) != "" {
				return svc.Run(ownService+name, refusal(exitBoth))
			}
			if opened && (takesAll(c) || hasV6(c) && !c.Interface.TableOff) { // it may be for programs itself by now
				// Rather no VPN than one with a hole that nobody knows of.
				s, err := newScreen(!hasV6(c), false)
				if err != nil {
					return svc.Run(ownService+name, refusal(services.ErrorFirewall))
				}
				go s.keep(name)
			}
			if s := clashes(name, c); s.any() {
				return svc.Run(ownService+name, &cell{name, c, s})
			}
		}
	}
	go keepDriverOf(ownService + name)
	return tunnel.Run(wireguardFile(name))
}

// eachService does something with all services of a kind.
func eachService(prefix string, do func(name string) error) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	names, err := m.ListServices()
	for _, n := range names {
		if strings.HasPrefix(n, prefix) {
			err = errors.Join(err, do(n))
		}
	}
	return err
}

// The installer stops the tunnels while it replaces this program.
func pauseTunnels() error {
	stop := func(name string) error { return switchService(name, false) }
	end := func(name string) error { return endEditing(name, svc.Stop) } // first: it may start a tunnel
	return errors.Join(eachService(editService, end), eachService(ownService, stop), releaseDriver())
}

// resumeTunnels starts them again. A new version of this program may need
// another driver, and Windows takes it only while no tunnel runs. If the
// internet needs one of these tunnels, the driver can only come afterwards, and
// then they start once more.
func resumeTunnels() error {
	exe, err := installed()
	if err != nil {
		return err
	}
	any := false
	err = eachService(ownService, func(name string) error {
		if !any {
			any = true
			if err := FetchDriver(exe, 20*time.Second); err != nil { // the tunnels are off meanwhile
				log.Print(err)
			}
		}
		return beginService(name)
	})
	if any {
		if err := FetchDriver(exe, 90*time.Second); err != nil {
			log.Print(err)
		}
	}
	return err
}

func clearTunnels() error {
	return errors.Join(pauseTunnels(), closeAll(), eachService(ownService, deleteService), deleteService(holdService))
}

// The rest needs the system's own account, for which the files are encrypted.

func readWireGuard(name string) (string, error) {
	file := wireguardFile(name)
	if file == "" {
		return "", errUnknown
	}
	b, err := os.ReadFile(file)
	if err == nil && filepath.Ext(file) == ".dpapi" {
		b, err = dpapi.Decrypt(b, name)
	}
	return string(b), err
}

// writeWireGuard replaces the settings of a connection. In ownDir they are
// always encrypted afterwards.
func writeWireGuard(name, text string) error {
	if err := checkWireGuard(name, text); err != nil {
		return err
	}
	file := wireguardFile(name)
	if file == "" {
		return errUnknown
	}
	target := file
	if isOwned(name) {
		target = filepath.Join(ownDir(), name+".conf.dpapi")
	}
	b := []byte(text)
	if filepath.Ext(target) == ".dpapi" {
		var err error
		if b, err = dpapi.Encrypt(b, name); err != nil {
			return err
		}
	}
	// The new file takes the place of the old one only when it is complete.
	next := filepath.Join(filepath.Dir(target), name+".new")
	defer os.Remove(next)
	err := errors.Join(os.WriteFile(next, nil, 0o600), onlyAdmins(next))
	if err == nil {
		err = os.WriteFile(next, b, 0o600)
	}
	if err == nil {
		err = os.Rename(next, target)
	}
	if err == nil && target != file {
		err = os.Remove(file)
	}
	return err
}
