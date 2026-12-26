package desktop

import (
	"errors"
	"fmt"
	"net"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"network-mesh/internal/config"
	"network-mesh/internal/elevate"
)

// Supported says whether the system can have a Windows desktop at all.
const Supported = true

const (
	serverKey   = `SYSTEM\CurrentControlSet\Control\Terminal Server`
	stationKey  = serverKey + `\WinStations\RDP-Tcp`
	policyKey   = `SOFTWARE\Policies\Microsoft\Windows NT\Terminal Services`
	firewallKey = `SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters\FirewallPolicy`
	rulesPolicy = `SOFTWARE\Policies\Microsoft\WindowsFirewall\FirewallRules`
	denyValue   = "fDenyTSConnections"
	service     = "TermService"
	// ruleName is our rule. Its text is in no language, so that it is found
	// again after the user has changed the language of the program.
	ruleName = "Network_Mesh Remote Desktop"
	// addedKey remembers the account that got the right to sign in from us.
	addedKey, addedValue = `SOFTWARE\Network_Mesh`, "DesktopUser"
)

// What the user can do something about. The text is the code for the UI.
var (
	errHome    = errors.New("desk_home")
	errManaged = errors.New("desk_managed")
	errBlocked = errors.New("desk_blocked")
	errRestart = errors.New("desk_restart")
)

func number(path, name string) (uint64, bool) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return 0, false
	}
	defer k.Close()
	n, _, err := k.GetIntegerValue(name)
	return n, err == nil
}

func texts(path string) (out []string) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return nil
	}
	defer k.Close()
	names, _ := k.ReadValueNames(0)
	for _, name := range names {
		if s, _, err := k.GetStringValue(name); err == nil {
			out = append(out, s)
		}
	}
	return out
}

// hasServer is false for the Home editions, all of which are called Core.
func hasServer() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return true
	}
	defer k.Close()
	edition, _, _ := k.GetStringValue("EditionID")
	return !strings.HasPrefix(edition, "Core")
}

func port() uint16 {
	if n, ok := number(stationKey, "PortNumber"); ok && n > 0 && n < 65536 {
		return uint16(n)
	}
	return 3389
}

// firewallOff reports whether no part of the Windows firewall is on, as with
// some antivirus programs.
func firewallOff() bool {
	for _, profile := range []string{"DomainProfile", "StandardProfile", "PublicProfile"} {
		if n, ok := number(firewallKey+`\`+profile, "EnableFirewall"); !ok || n != 0 {
			return false
		}
	}
	return true
}

func letIn() bool {
	return firewallOff() || passes(append(texts(firewallKey+`\FirewallRules`), texts(rulesPolicy)...), strconv.Itoa(int(port())))
}

// Look needs no rights.
func Look() (State, error) {
	s := State{Can: hasServer(), Port: port(), Firewall: letIn()}
	deny, ok := number(policyKey, denyValue)
	if s.Managed = ok; !ok {
		deny, ok = number(serverKey, denyValue)
	}
	s.On = ok && deny == 0
	s.Service = running()
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return s, err
	}
	name, domain, _, err := u.User.Sid.LookupAccount("")
	if err != nil {
		return s, err
	}
	s.User = domain + `\` + name
	s.Member, err = maySignIn()
	return s, err
}

func running() bool {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(m)
	h, err := windows.OpenService(m, windows.StringToUTF16Ptr(service), windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(h)
	var st windows.SERVICE_STATUS
	return windows.QueryServiceStatus(h, &st) == nil && st.CurrentState == windows.SERVICE_RUNNING
}

// maySignIn looks for the two groups that may, also when the program itself
// does not run as administrator.
func maySignIn() (bool, error) {
	groups, err := windows.GetCurrentProcessToken().GetTokenGroups()
	if err != nil {
		return false, err
	}
	for _, g := range groups.AllGroups() {
		if g.Sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) || g.Sid.IsWellKnown(windows.WinBuiltinRemoteDesktopUsersSid) {
			return true, nil
		}
	}
	// A right that was given a moment ago comes into effect at the next sign-in.
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && u.User.Sid.String() == added(), err
}

func added() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, addedKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return ""
	}
	defer k.Close()
	s, _, _ := k.GetStringValue(addedValue)
	return s
}

// Set asks the administrator to turn the access on or off.
func Set(exe string, on bool) error {
	args := []string{"helper", "desktop", "off"}
	if on {
		args[2] = "on"
		if member, err := maySignIn(); err != nil {
			return err
		} else if !member { // the administrator can be somebody else
			u, err := windows.GetCurrentProcessToken().GetTokenUser()
			if err != nil {
				return err
			}
			args = append(args, u.User.Sid.String())
		}
	}
	_, err := elevate.Run(exe, args...)
	if err != nil && strings.HasPrefix(err.Error(), "desk_") { // one of those below
		return &config.Error{Code: err.Error()}
	}
	return err
}

// Helper is the administrator's part.
func Helper(args []string) error {
	switch {
	case len(args) == 1 && args[0] == "off":
		return turnOff()
	case len(args) == 1 && args[0] == "on":
		return turnOn("")
	case len(args) == 2 && args[0] == "on":
		return turnOn(args[1])
	}
	return errUsage
}

func setNumber(path, name string, v uint32) error {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, path, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetDWordValue(name, v)
}

func turnOn(sid string) error {
	if !hasServer() {
		return errHome
	}
	if _, managed := number(policyKey, denyValue); managed {
		return errManaged
	}
	if sid != "" {
		if err := allow(sid); err != nil {
			return err
		}
	}
	// The password is checked before a desktop is started for the stranger.
	if err := setNumber(stationKey, "UserAuthentication", 1); err != nil {
		return err
	}
	if !letIn() {
		if err := openFirewall(); err != nil {
			return err
		}
		if !letIn() {
			return errBlocked
		}
	}
	if err := startService(); err != nil {
		return err
	}
	if err := setNumber(serverKey, denyValue, 0); err != nil {
		return err
	}
	// The service notices the switch by itself, but not at once.
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port())))
	for range 40 {
		if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
			return c.Close()
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errRestart
}

func turnOff() error {
	if _, managed := number(policyKey, denyValue); managed {
		return errManaged
	}
	err := setNumber(serverKey, denyValue, 1)
	netsh("delete", "rule", "name="+ruleName) // fails if there is none
	if sid := added(); sid != "" {
		err = errors.Join(err, member(sid, "NetLocalGroupDelMembers"))
		if k, kerr := registry.OpenKey(registry.LOCAL_MACHINE, addedKey, registry.SET_VALUE|registry.WOW64_64KEY); kerr == nil {
			k.DeleteValue(addedValue)
			k.Close()
		}
	}
	return err
}

func startService() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(service)
	if err != nil {
		return err
	}
	defer s.Close()
	c, err := s.Config()
	if err != nil {
		return err
	}
	if c.StartType == mgr.StartDisabled {
		c.StartType = mgr.StartManual
		c.Password = ""
		if err := s.UpdateConfig(c); err != nil {
			return err
		}
	}
	if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return err
	}
	for range 60 {
		if st, err := s.Query(); err != nil {
			return err
		} else if st.State == svc.Running {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("%s does not start", service)
}

func netsh(args ...string) error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	c := exec.Command(filepath.Join(dir, "netsh.exe"), append([]string{"advfirewall", "firewall"}, args...)...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("netsh: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// openFirewall lets in private networks only: at home, at work and VPNs, but
// not the internet. Tailscale's own program has a rule of its own.
func openFirewall() error {
	netsh("delete", "rule", "name="+ruleName)
	from := "remoteip=localsubnet,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,fc00::/7"
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	for _, proto := range []string{"TCP", "UDP"} {
		if err := netsh("add", "rule", "name="+ruleName, "dir=in", "action=allow", "protocol="+proto,
			"localport="+strconv.Itoa(int(port())), "program="+filepath.Join(dir, "svchost.exe"), "service="+service, from); err != nil {
			return err
		}
	}
	return nil
}

// allow puts an account into the group of those who may sign in from afar.
func allow(sid string) error {
	if err := member(sid, "NetLocalGroupAddMembers"); err != nil {
		return err
	}
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, addedKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(addedValue, sid)
}

func member(text, call string) error {
	sid, err := windows.StringToSid(text)
	if err != nil {
		return &config.Error{Code: "bad_user"}
	}
	if _, _, kind, err := sid.LookupAccount(""); err != nil {
		return err
	} else if kind != windows.SidTypeUser {
		return &config.Error{Code: "bad_user"}
	}
	users, err := windows.CreateWellKnownSid(windows.WinBuiltinRemoteDesktopUsersSid)
	if err != nil {
		return err
	}
	name, _, _, err := users.LookupAccount("") // it depends on the language of Windows
	if err != nil {
		return err
	}
	group, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	const alreadyIn, notIn = 1378, 1377
	members := [1]*windows.SID{sid} // LOCALGROUP_MEMBERS_INFO_0
	code, _, _ := windows.NewLazySystemDLL("netapi32.dll").NewProc(call).Call(0, uintptr(unsafe.Pointer(group)), 0, uintptr(unsafe.Pointer(&members)), 1)
	if code != 0 && code != alreadyIn && code != notIn {
		return syscall.Errno(code)
	}
	return nil
}
