// Package rescue opens the internet again when Netmost itself is broken. It
// must not need anything of Netmost, so it uses only Windows and has its own
// copy of the few names that it looks for. The tests compare them.
package rescue

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	LockService = "NetworkMeshLock" // internal/lock
	NetService  = "NetworkMeshNet"  // internal/netsetup, closes single programs
	Key         = `SOFTWARE\Network_Mesh`
	KnownKey    = Key + `\LockServers`
	PlanValue   = "Net"
	HostsBegin  = "\r\n# Network_Mesh servers begin (removed when its protection is off)\r\n"
	HostsEnd    = "# Network_Mesh servers end\r\n"
	StartRules  = 64
)

// Rules of Windows for names (NRPT). They lead to NetService: those of SiteNames
// all sites, those of DeviceNames only the devices of networks.
const (
	RulesLocal  = `SYSTEM\CurrentControlSet\Services\Dnscache\Parameters\DnsPolicyConfig`
	RulesPolicy = `SOFTWARE\Policies\Microsoft\Windows NT\DNSClient\DnsPolicyConfig`
	SiteNames   = `{6f1d4a52-90c3-4b7e-a15c-2e770b93da`
	DeviceNames = `{6f1d4a52-90c3-4b7e-a15c-2e770b93d8`
)

// LockValues are what the protection has in Key. The choice goes last: while it
// is there, Netmost says that something may be closed.
var LockValues = []string{"LockOpen", "LockError", "LockReady", "Lock"}

var (
	LockProvider  = windows.GUID{Data1: 0x3c0f7a86, Data2: 0x52be, Data3: 0x4e0a, Data4: [8]byte{0x8b, 0x31, 0xd4, 0x6e, 0x90, 0x1f, 0x25, 0xc7}}
	GuardProvider = windows.GUID{Data1: 0x6f1d4a52, Data2: 0x90c3, Data3: 0x4b7e, Data4: [8]byte{0xa1, 0x5c, 0x2e, 0x77, 0x0b, 0x93, 0xd9, 0x01}}
)

// StartRule is a filter for the start of Windows, which its list does not show.
func StartRule(i int) windows.GUID {
	return windows.GUID{Data1: 0x3c103000 + uint32(i), Data2: 0x52be, Data3: 0x4e0a, Data4: LockProvider.Data4}
}

// Free turns off "No internet without a VPN" and the rules that keep single
// programs from the internet. It goes on after an error, and an error means that
// something may still be closed. found is false if nothing was closed.
func Free() (found bool, err error) {
	e, err := openEngine()
	if err != nil {
		return false, err
	}
	defer e.close()
	lock, guard, err := e.filters()
	if err != nil {
		return false, err
	}
	// Sites whose names lead to a service that is broken do not open either.
	programs := len(guard) > 0 || len(names(SiteNames)) > 0
	stopped, errs := stop(LockService)
	found = stopped || programs || len(lock) > 0
	if programs { // or it would close them again
		_, err := stop(NetService)
		errs = errors.Join(errs, err)
	}
	// What was busy when its service ended may have put some back.
	for try := 0; ; try++ {
		var left error
		for i := range StartRules {
			there, err := e.remove(StartRule(i))
			found = found || there
			left = errors.Join(left, err)
		}
		if lock, guard, err = e.filters(); err != nil {
			return found, errors.Join(errs, err)
		}
		for _, id := range slices.Concat(lock, guard) {
			_, err := e.remove(id)
			left = errors.Join(left, err)
		}
		if try > 0 && len(lock)+len(guard) == 0 && left == nil {
			break
		}
		if try == 5 {
			return found, errors.Join(errs, left, errors.New("the rules come back"))
		}
		time.Sleep(700 * time.Millisecond)
	}
	if programs {
		errs = errors.Join(errs, dropNames())
	}
	if errs != nil { // a service is left and may close everything again
		return found, errs
	}
	return found, forget(programs)
}

// names lists the rules for names whose ID begins so, with their whole paths.
func names(prefix string) (out []string) {
	for _, base := range []string{RulesLocal, RulesPolicy} {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, base, registry.READ|registry.WOW64_64KEY)
		if err != nil {
			continue
		}
		ids, _ := k.ReadSubKeyNames(0)
		k.Close()
		for _, id := range ids {
			if strings.HasPrefix(strings.ToLower(id), prefix) {
				out = append(out, base+`\`+id)
			}
		}
	}
	return out
}

// dropNames deletes these rules, once their service is gone, and tells the DNS
// client.
func dropNames() (errs error) {
	policy := false
	for _, path := range slices.Concat(names(SiteNames), names(DeviceNames)) {
		policy = policy || strings.HasPrefix(path, RulesPolicy)
		if err := registry.DeleteKey(registry.LOCAL_MACHINE, path); err != nil && !errors.Is(err, registry.ErrNotExist) {
			errs = errors.Join(errs, err)
		}
	}
	if policy {
		// An empty key there would make Windows ignore the rules of others.
		if k, err := registry.OpenKey(registry.LOCAL_MACHINE, RulesPolicy, registry.READ); err == nil {
			i, err := k.Stat()
			k.Close()
			if err == nil && i.SubKeyCount == 0 && i.ValueCount == 0 {
				registry.DeleteKey(registry.LOCAL_MACHINE, RulesPolicy)
			}
		}
		// Windows reads policies again only when told to. The function that
		// netsetup has for that works only for the system itself.
		const machine, force = 1, 1
		windows.NewLazySystemDLL("userenv.dll").NewProc("RefreshPolicyEx").Call(machine, force)
	}
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return errs
	}
	defer windows.CloseServiceHandle(m)
	name, _ := windows.UTF16PtrFromString("Dnscache")
	s, err := windows.OpenService(m, name, windows.SERVICE_PAUSE_CONTINUE)
	if err != nil {
		return errs
	}
	defer windows.CloseServiceHandle(s)
	var st windows.SERVICE_STATUS
	windows.ControlService(s, windows.SERVICE_CONTROL_PARAMCHANGE, &st)
	return errs
}

// forget deletes what would bring the rules back.
func forget(programs bool) error {
	// Old addresses there close nothing, so they are no reason to say that the
	// internet may still be closed.
	hosts()
	var errs error
	windows.NewLazySystemDLL("dnsapi.dll").NewProc("DnsFlushResolverCache").Call()
	if err := registry.DeleteKey(registry.LOCAL_MACHINE, KnownKey); err != nil && !errors.Is(err, registry.ErrNotExist) {
		errs = errors.Join(errs, err)
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, Key, registry.SET_VALUE|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return errs
	}
	if err != nil {
		return errors.Join(errs, err)
	}
	defer k.Close()
	values := LockValues
	if programs {
		values = append([]string{PlanValue}, values...)
	}
	for _, v := range values {
		if err := k.DeleteValue(v); err != nil && !errors.Is(err, registry.ErrNotExist) {
			errs = errors.Join(errs, err)
		}
	}
	return errs
}

// stop ends a service, even one that hangs, and deletes it.
func stop(name string) (there bool, err error) {
	m, err := mgr.Connect()
	if err != nil {
		return false, err
	}
	defer m.Disconnect()
	s, err := m.OpenService(name)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	defer s.Close()
	s.ResetRecoveryActions() // Windows must not start it again
	s.Control(svc.Stop)
	st, err := s.Query()
	for range 32 {
		if err != nil || st.State == svc.Stopped {
			break
		}
		time.Sleep(250 * time.Millisecond)
		st, err = s.Query()
	}
	if err == nil && st.State != svc.Stopped && st.ProcessId != 0 {
		err = kill(st.ProcessId)
	}
	if derr := s.Delete(); !errors.Is(derr, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
		err = errors.Join(err, derr)
	}
	if err != nil {
		return true, fmt.Errorf("%s: %w", name, err)
	}
	return true, nil
}

func kill(pid uint32) error {
	p, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return nil // it is gone
	}
	if err != nil {
		return err
	}
	defer windows.CloseHandle(p)
	terr := windows.TerminateProcess(p, 1)
	if e, err := windows.WaitForSingleObject(p, 5000); err != nil || e != windows.WAIT_OBJECT_0 {
		return errors.Join(terr, err, windows.ERROR_TIMEOUT)
	}
	return nil
}

// hosts takes the servers of VPNs out of the hosts file. The rest of the file,
// and its rights, stay.
func hosts() error {
	path, err := hostsFile()
	if err != nil {
		return err
	}
	old, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	b := without(old)
	if len(b) == len(old) {
		return nil
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	for range 10 { // the DNS client reads it at times
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			break
		}
		time.Sleep(200 * time.Millisecond)
		f, err = os.OpenFile(path, os.O_RDWR, 0)
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteAt(b, 0); err != nil {
		return err
	}
	return f.Truncate(int64(len(b)))
}

func hostsFile() (string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\Tcpip\Parameters`, registry.QUERY_VALUE)
	if err == nil {
		defer k.Close()
		if dir, _, err := k.GetStringValue("DataBasePath"); err == nil {
			if dir, err = registry.ExpandString(dir); err == nil && dir != "" {
				return filepath.Join(dir, "hosts"), nil
			}
		}
	}
	dir, err := windows.GetSystemDirectory()
	return filepath.Join(dir, "drivers", "etc", "hosts"), err
}

func without(b []byte) []byte {
	for {
		i := bytes.Index(b, []byte(HostsBegin))
		if i < 0 {
			return b
		}
		n := bytes.Index(b[i:], []byte(HostsEnd))
		if n < 0 { // somebody has cut it
			return b
		}
		b = slices.Concat(b[:i], b[i+n+len(HostsEnd):])
	}
}

// The filters of Windows (WFP), without a library that wants to understand all
// of them: it fails when another program has one that it does not know.
var (
	fwp           = windows.NewLazySystemDLL("fwpuclnt.dll")
	engineOpen    = fwp.NewProc("FwpmEngineOpen0")
	engineClose   = fwp.NewProc("FwpmEngineClose0")
	enumOpen      = fwp.NewProc("FwpmFilterCreateEnumHandle0")
	enumNext      = fwp.NewProc("FwpmFilterEnum0")
	enumClose     = fwp.NewProc("FwpmFilterDestroyEnumHandle0")
	filterDelete  = fwp.NewProc("FwpmFilterDeleteByKey0")
	freeMemory    = fwp.NewProc("FwpmFreeMemory0")
	errNoFilter   = syscall.Errno(windows.FWP_E_FILTER_NOT_FOUND)
	errNoEndpoint = syscall.Errno(1753) // EPT_S_NOT_REGISTERED: the service is off
)

// filterHead is the beginning of FWPM_FILTER0.
type filterHead struct {
	key               windows.GUID
	name, description *uint16
	flags             uint32
	provider          *windows.GUID
}

type engine windows.Handle

// call takes pointers as numbers. Without the next line Go could move what they
// point to while Windows writes there: a list of filters would look empty and
// the internet stay closed. go vet does not see that.
//
//go:uintptrescapes
func call(p *windows.LazyProc, args ...uintptr) error {
	if err := p.Find(); err != nil {
		return err
	}
	if r, _, _ := p.Call(args...); r != 0 {
		return fmt.Errorf("%s: %w", p.Name, syscall.Errno(r))
	}
	return nil
}

func openEngine() (e engine, err error) {
	const winNT = 10
	open := func() error { return call(engineOpen, 0, winNT, 0, 0, uintptr(unsafe.Pointer(&e))) }
	if err = open(); errors.Is(err, errNoEndpoint) {
		if m, merr := mgr.Connect(); merr == nil {
			defer m.Disconnect()
			if s, serr := m.OpenService("BFE"); serr == nil {
				defer s.Close()
				s.Start()
			}
		}
		for range 20 {
			time.Sleep(500 * time.Millisecond)
			if err = open(); err == nil {
				break
			}
		}
	}
	return e, err
}

func (e engine) close() { call(engineClose, uintptr(e)) }

// filters lists those of the protection and those of single programs.
func (e engine) filters() (lock, guard []windows.GUID, err error) {
	var enum windows.Handle
	if err := call(enumOpen, uintptr(e), 0, uintptr(unsafe.Pointer(&enum))); err != nil {
		return nil, nil, err
	}
	defer call(enumClose, uintptr(e), uintptr(enum))
	for {
		const page = 100
		var (
			list **filterHead
			n    uint32
		)
		if err := call(enumNext, uintptr(e), uintptr(enum), page, uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&n))); err != nil {
			return nil, nil, err
		}
		if n == 0 {
			return lock, guard, nil
		}
		for _, f := range unsafe.Slice(list, n) {
			switch {
			case f.provider == nil:
			case *f.provider == LockProvider:
				lock = append(lock, f.key)
			case *f.provider == GuardProvider:
				guard = append(guard, f.key)
			}
		}
		freeMemory.Call(uintptr(unsafe.Pointer(&list)))
	}
}

// remove deletes a filter and reports whether it was there.
func (e engine) remove(id windows.GUID) (bool, error) {
	err := call(filterDelete, uintptr(e), uintptr(unsafe.Pointer(&id)))
	if errors.Is(err, errNoFilter) {
		return false, nil
	}
	return err == nil, err
}
