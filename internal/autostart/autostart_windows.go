package autostart

import (
	"errors"
	"fmt"
	"os/exec"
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
	// These names come from the first name of the program, Tailscale Many. They
	// stay, so that an update finds them.
	serviceName = "TailscaleMany"
	// The service runs under its own unprivileged account. It gets access to
	// the data directory and the executable, and to nothing else of the user.
	// LocalSystem would be dangerous: the executable is usually in a place
	// where any program of the user can replace it.
	serviceUser = `NT SERVICE\` + serviceName
	runKey      = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue    = "TailscaleMany"
)

// Login reports whether the program starts at login.
func Login(t Target) bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(runValue)
	return err == nil && v == windows.ComposeCommandLine(append([]string{t.Exe}, t.loginArgs()...))
}

// SetLogin turns starting at login on or off.
func SetLogin(t Target, on bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if on {
		return k.SetStringValue(runValue, windows.ComposeCommandLine(append([]string{t.Exe}, t.loginArgs()...)))
	}
	if err := k.DeleteValue(runValue); !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// ServiceSupported reports whether services can be used.
func ServiceSupported() bool { return true }

// MoveLogin points an existing entry of another copy of the program to this one.
func MoveLogin(t Target) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()
	if _, _, err := k.GetStringValue(runValue); err != nil {
		return nil
	}
	return SetLogin(t, true)
}

// moveLoginTo makes an existing login entry start exe with the same arguments.
func moveLoginTo(exe string) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	v, _, err := k.GetStringValue(runValue)
	if err != nil {
		return
	}
	if args, err := windows.DecomposeCommandLine(v); err == nil && len(args) > 0 {
		args[0] = exe
		k.SetStringValue(runValue, windows.ComposeCommandLine(args))
	}
}

// serviceTarget returns what the installed service runs.
func serviceTarget() (Target, bool) {
	// mgr.Connect asks for rights that an ordinary user does not have.
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return Target{}, false
	}
	defer windows.CloseServiceHandle(m)
	h, err := windows.OpenService(m, windows.StringToUTF16Ptr(serviceName), windows.SERVICE_QUERY_CONFIG)
	if err != nil {
		return Target{}, false
	}
	s := mgr.Service{Name: serviceName, Handle: h}
	defer s.Close()
	c, err := s.Config()
	if err != nil {
		return Target{}, false
	}
	args, err := windows.DecomposeCommandLine(c.BinaryPathName)
	if err != nil || len(args) < 3 {
		return Target{}, false
	}
	return Target{args[0], args[2]}, true
}

// ServiceInstalled reports whether the service exists for this target.
func ServiceInstalled(t Target) bool {
	s, ok := serviceTarget()
	return ok && strings.EqualFold(s.Exe, t.Exe) && strings.EqualFold(s.Dir, t.Dir)
}

// ServiceExists reports whether a service has this data directory, even if it
// runs another copy of the program.
func ServiceExists(t Target) bool {
	s, ok := serviceTarget()
	return ok && strings.EqualFold(s.Dir, t.Dir)
}

// UpdateService makes an existing service run exe and starts it. The installer
// calls this after it has replaced the program.
func UpdateService(exe string) error {
	moveLoginTo(exe)
	s, ok := serviceTarget()
	if !ok {
		return nil
	}
	return InstallService(Target{exe, s.Dir})
}

// InstallService creates and starts the service, asking for administrator
// rights if needed.
func InstallService(t Target) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return runElevated(t, "install")
	}
	if err := RemoveService(t); err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.CreateService(serviceName, t.Exe, mgr.Config{
		DisplayName:      "Network_Mesh",
		Description:      "Several Tailscale networks at once, with bridges between them",
		StartType:        mgr.StartAutomatic,
		DelayedAutoStart: true,
		ServiceStartName: serviceUser,
	}, t.serviceArgs()...)
	if err != nil {
		return err
	}
	defer s.Close()
	err = func() error {
		// The account exists only once the service does.
		if err := icacls(t.Dir, "/grant", serviceUser+":(OI)(CI)M", "/T", "/C"); err != nil {
			return err
		}
		if err := icacls(t.Exe, "/grant", serviceUser+":RX"); err != nil {
			return err
		}
		if err := s.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 10 * time.Second}}, 86400); err != nil {
			return err
		}
		if err := s.SetRecoveryActionsOnNonCrashFailures(true); err != nil {
			return err
		}
		return s.Start()
	}()
	if err != nil {
		RemoveService(t)
	}
	return err
}

// RemoveService stops and deletes the service, asking for administrator rights
// if needed.
func RemoveService(t Target) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return runElevated(t, "remove")
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	}
	if err != nil {
		return err
	}
	s.Control(svc.Stop)
	for range 40 {
		if st, err := s.Query(); err != nil || st.State == svc.Stopped {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	icacls(t.Dir, "/remove", serviceUser, "/T", "/C")
	icacls(t.Exe, "/remove", serviceUser)
	err = s.Delete()
	s.Close()
	// Deletion completes when the last handle is closed.
	for range 20 {
		s, oerr := m.OpenService(serviceName)
		if oerr != nil {
			break
		}
		s.Close()
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

func icacls(path string, args ...string) error {
	c := exec.Command("icacls", append([]string{path}, args...)...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("icacls %s: %w: %s", path, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// shellExecuteInfo is SHELLEXECUTEINFOW.
type shellExecuteInfo struct {
	size      uint32
	mask      uint32
	hwnd      uintptr
	verb      *uint16
	file      *uint16
	params    *uint16
	directory *uint16
	show      int32
	instApp   uintptr
	idList    uintptr
	class     *uint16
	keyClass  uintptr
	hotKey    uint32
	iconOrMon uintptr
	hProcess  windows.Handle
}

var shellExecuteEx = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

// runElevated runs "service <action>" of this program as administrator and
// waits for it.
func runElevated(t Target, action string) error {
	const seeMaskNoCloseProcess = 0x40
	params := windows.ComposeCommandLine([]string{"-dir", t.Dir, "service", action})
	info := shellExecuteInfo{
		mask:   seeMaskNoCloseProcess,
		verb:   windows.StringToUTF16Ptr("runas"),
		file:   windows.StringToUTF16Ptr(t.Exe),
		params: windows.StringToUTF16Ptr(params),
		show:   windows.SW_HIDE,
	}
	info.size = uint32(unsafe.Sizeof(info))
	if ok, _, err := shellExecuteEx.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return ErrDeclined
		}
		return err
	}
	defer windows.CloseHandle(info.hProcess)
	if _, err := windows.WaitForSingleObject(info.hProcess, windows.INFINITE); err != nil {
		return err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.hProcess, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("could not %s the service (exit code %d)", action, code)
	}
	return nil
}

// RunService runs the service's work until Windows stops it.
func RunService(work func(stop <-chan struct{}) error) error {
	return svc.Run(serviceName, handler(work))
}

type handler func(stop <-chan struct{}) error

func (work handler) Execute(_ []string, req <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	stop, done := make(chan struct{}), make(chan error, 1)
	go func() { done <- work(stop) }()
	st <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	stopping := false
	for {
		select {
		case err := <-done:
			if err != nil {
				return true, 1 // counts as a failure, so Windows starts it again
			}
			return false, 0
		case r := <-req:
			switch r.Cmd {
			case svc.Interrogate:
				st <- r.CurrentStatus
			case svc.Stop, svc.Shutdown:
				if !stopping {
					stopping = true
					st <- svc.Status{State: svc.StopPending, WaitHint: 10000}
					close(stop)
				}
			}
		}
	}
}
