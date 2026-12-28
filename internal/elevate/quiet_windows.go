package elevate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/tailscale/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"network-mesh/internal/steer"
)

// Windows would ask for a confirmation before each run of the administrator's
// part. So the installer, which the user has confirmed, registers a service that
// starts it instead. It works
//   - only for users who are administrators of this computer, that is for those
//     who could confirm the question themselves. All others are asked, as before;
//   - only for programs from the folder of this program;
//   - only for what Quiet allows.
//
// The administrator's part runs with the rights and in the session of the user,
// as after the question. The service runs only while it has something to do.
const (
	quietService = "NetworkMeshQuiet"
	quietPipe    = `\\.\pipe\NetworkMeshQuiet`
	quietIdle    = 2 * time.Minute
	// Reading and writing, but not making another end of the same pipe.
	pipeAccess = 0x12019b
	maxRequest = 16 << 20
)

type request struct {
	Args []string `json:"args"`
	File []byte   `json:"file,omitempty"` // what is in the file that Args name last
}

// reply comes twice: first whether the service does it, then the result.
type reply struct {
	Taken  bool   `json:"taken,omitempty"`
	Error  string `json:"error,omitempty"`
	Output string `json:"output,omitempty"`
}

// Ours reports whether a program from this program's folder, which only
// administrators can change, is at the other end of a pipe.
func Ours(c net.Conn, find func(windows.Handle, *uint32) error) bool {
	p, ok := c.(interface{ Fd() uintptr })
	if !ok {
		return false
	}
	var pid uint32
	if find(windows.Handle(p.Fd()), &pid) != nil {
		return false
	}
	own, err := os.Executable()
	return err == nil && strings.EqualFold(filepath.Dir(steer.Path(pid)), filepath.Dir(steer.Real(own)))
}

// Quietly does what Run does without a question, if it can. done is false if
// nothing has happened, so that the user has to be asked.
func Quietly(args ...string) (out string, done bool, err error) {
	me := windows.GetCurrentProcessToken()
	user, err := me.GetTokenUser()
	if err != nil || me.IsElevated() || !Quiet(args, user.User.Sid.String()) {
		return "", false, nil
	}
	r := request{Args: args}
	if carries(args) {
		if r.File, err = os.ReadFile(args[3]); err != nil {
			return "", true, err
		}
	}
	c := quietConn()
	if c == nil {
		return "", false, nil
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(20 * time.Second))
	in, a := json.NewDecoder(c), reply{}
	if json.NewEncoder(c).Encode(r) != nil || in.Decode(&a) != nil || !a.Taken {
		return "", false, nil
	}
	c.SetDeadline(time.Time{})
	a = reply{}
	if err := in.Decode(&a); err != nil {
		return "", true, errors.New("the administrator's part was interrupted")
	}
	if a.Error != "" {
		return "", true, errors.New(a.Error)
	}
	return a.Output, true, nil
}

// quietConn starts the service if it does not run, and connects to it.
func quietConn() net.Conn {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return nil
	}
	defer windows.CloseServiceHandle(m)
	h, err := windows.OpenService(m, windows.StringToUTF16Ptr(quietService), windows.SERVICE_START|windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return nil
	}
	defer windows.CloseServiceHandle(h)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		// It may be ending at the moment, and then has to start again.
		if err := windows.StartService(h, 0, nil); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) && !errors.Is(err, windows.ERROR_SERVICE_CANNOT_ACCEPT_CTRL) {
			return nil
		}
		c, err := winio.DialPipeAccessImpLevel(ctx, quietPipe, pipeAccess, winio.PipeImpLevelIdentification)
		if err == nil {
			if Ours(c, windows.GetNamedPipeServerProcessId) {
				return c
			}
			c.Close()
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil
}

// Protected reports whether only administrators can replace exe.
func Protected(exe string) bool {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	return err == nil && strings.HasPrefix(strings.ToLower(filepath.Clean(exe)), strings.ToLower(dir)+`\`)
}

// Asks reports whether Windows asks before each change. can is false if this
// user cannot choose that here.
func Asks() (asks, can bool) {
	exe, err := os.Executable()
	if err != nil || !Protected(exe) || !limited(windows.GetCurrentProcessToken()) || alwaysAsk() {
		return true, false
	}
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return true, false
	}
	defer windows.CloseServiceHandle(m)
	h, err := windows.OpenService(m, windows.StringToUTF16Ptr(quietService), windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return true, true
	}
	windows.CloseServiceHandle(h)
	return false, true
}

// SetAsks changes that, after a question.
func SetAsks(exe string, on bool) error {
	_, err := Run(exe, "helper", "quiet", map[bool]string{true: "off", false: "on"}[on])
	return err
}

// askValue is there if the user wants the questions, so that an update does not
// take them away again.
const askValue = "AskAlways"

// Setup is the administrator's part: "install" and "remove" are for the
// installer, "on" and "off" for the user's choice.
func Setup(exe, action string) error {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, reportKey, registry.QUERY_VALUE|registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	switch action {
	case "install":
		_, _, err := k.GetIntegerValue(askValue)
		return register(exe, errors.Is(err, registry.ErrNotExist))
	case "on":
		if err := k.DeleteValue(askValue); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return register(exe, true)
	case "off":
		return errors.Join(k.SetDWordValue(askValue, 1), register(exe, false))
	case "remove":
		return register(exe, false)
	}
	return errors.New("bad request")
}

func register(exe string, on bool) error {
	if on && !Protected(exe) {
		return errors.New("the program has to be installed for this") // or anybody could change what it starts
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(quietService)
	switch {
	case errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) && !on:
		return nil
	case errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST):
		s, err = m.CreateService(quietService, exe, mgr.Config{
			DisplayName: "Network_Mesh permissions",
			Description: "Lets Network_Mesh change networks without a question from Windows each time",
			StartType:   mgr.StartManual,
		}, "quietservice")
		if err != nil {
			return err
		}
	case err != nil:
		return err
	case on:
		var c mgr.Config
		if c, err = s.Config(); err == nil {
			c.BinaryPathName, c.StartType = windows.ComposeCommandLine([]string{exe, "quietservice"}), mgr.StartManual
			err = s.UpdateConfig(c)
		}
	}
	defer s.Close()
	if err != nil {
		return err
	}
	if !on {
		s.Control(svc.Stop)
		return s.Delete()
	}
	// Whoever sits at this computer may start it. It checks who asks.
	sd, err := windows.SecurityDescriptorFromString("D:(A;;CCLCSWRPWPDTLOCRRC;;;SY)(A;;CCDCLCSWRPWPDTLOCRSDRCWDWO;;;BA)(A;;CCLCSWRPLOCRRC;;;IU)(A;;CCLCSWLOCRRC;;;SU)")
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetSecurityInfo(s.Handle, windows.SE_SERVICE, windows.DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

// RunService is the service.
func RunService() error { return svc.Run(quietService, &quiet{}) }

type quiet struct {
	one sync.Mutex // the administrator's part leaves its result in one place
}

func (q *quiet) Execute(_ []string, req <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	ln, err := winio.ListenPipe(quietPipe, &winio.PipeConfig{SecurityDescriptor: "D:P(D;;GA;;;NU)(A;;GA;;;SY)(A;;0x12019b;;;IU)"})
	if err != nil {
		return false, 1
	}
	defer ln.Close()
	clearClosed()
	st <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	came, gone := make(chan struct{}), make(chan struct{})
	quit := make(chan struct{})
	defer close(quit)
	tell := func(c chan struct{}) bool {
		select {
		case c <- struct{}{}:
			return true
		case <-quit:
			return false
		}
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil || !tell(came) {
				return
			}
			go func() {
				defer tell(gone)
				defer c.Close()
				q.serve(c)
			}()
		}
	}()
	busy, idle := 0, time.NewTimer(quietIdle)
	for {
		select {
		case <-came:
			busy++
		case <-gone:
			busy--
			idle.Reset(quietIdle)
		case <-idle.C:
			if busy == 0 {
				return false, 0
			}
		case r := <-req:
			switch r.Cmd {
			case svc.Interrogate:
				st <- r.CurrentStatus
			case svc.Stop, svc.Shutdown:
				return false, 0 // the installer waits, and may be what runs now
			}
		}
	}
}

func (q *quiet) serve(c net.Conn) {
	c.SetDeadline(time.Now().Add(15 * time.Second))
	out := json.NewEncoder(c)
	var r request
	if json.NewDecoder(io.LimitReader(c, maxRequest)).Decode(&r) != nil {
		return
	}
	token, err := q.admit(c, r)
	if err != nil {
		log.Print(err)
		out.Encode(reply{})
		return
	}
	defer token.Close()
	if out.Encode(reply{Taken: true}) != nil {
		return
	}
	q.one.Lock()
	defer q.one.Unlock()
	text, err := perform(token, r)
	a := reply{Output: text}
	if err != nil {
		a = reply{Error: err.Error()}
	}
	c.SetDeadline(time.Now().Add(15 * time.Second))
	out.Encode(a)
}

// admit returns the administrator's rights of the user at the other end, if the
// user has any and may have this done.
func (q *quiet) admit(c net.Conn, r request) (windows.Token, error) {
	if !Ours(c, windows.GetNamedPipeClientProcessId) {
		return 0, errors.New("the program that asks is not from this folder")
	}
	if alwaysAsk() {
		return 0, errors.New("this computer is set to ask always")
	}
	user, err := caller(c)
	if err != nil {
		return 0, err
	}
	defer user.Close()
	who, err := user.GetTokenUser()
	if err != nil {
		return 0, err
	}
	if !Quiet(r.Args, who.User.Sid.String()) || carries(r.Args) != (r.File != nil) {
		return 0, errors.New("this needs a question")
	}
	if !limited(user) {
		return 0, errors.New("the user is not an administrator")
	}
	linked, err := user.GetLinkedToken()
	if err != nil {
		return 0, err
	}
	defer linked.Close()
	var look windows.Token
	if err := windows.DuplicateTokenEx(linked, windows.TOKEN_QUERY, nil, windows.SecurityIdentification, windows.TokenImpersonation, &look); err != nil {
		return 0, err
	}
	defer look.Close()
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return 0, err
	}
	if ok, err := look.IsMember(admins); err != nil || !ok {
		return 0, errors.Join(errors.New("the user is not an administrator"), err)
	}
	var full windows.Token
	err = windows.DuplicateTokenEx(linked, windows.MAXIMUM_ALLOWED, nil, windows.SecurityImpersonation, windows.TokenPrimary, &full)
	return full, err
}

// limited reports whether these are the rights of an administrator who has the
// other half of them for what is confirmed. Nobody else has such a pair.
func limited(t windows.Token) bool {
	const tokenElevationTypeLimited = 3
	var kind, n uint32
	err := windows.GetTokenInformation(t, windows.TokenElevationType, (*byte)(unsafe.Pointer(&kind)), 4, &n)
	return err == nil && kind == tokenElevationTypeLimited
}

// alwaysAsk reports whether somebody has set Windows to ask administrators for
// their password, or about everything. This program respects such a wish.
func alwaysAsk() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return !errors.Is(err, registry.ErrNotExist)
	}
	defer k.Close()
	n, _, err := k.GetIntegerValue("ConsentPromptBehaviorAdmin")
	if err != nil {
		return !errors.Is(err, registry.ErrNotExist)
	}
	return n >= 1 && n <= 4 // 5 is the usual one, 0 never asks
}

var impersonate = windows.NewLazySystemDLL("advapi32.dll").NewProc("ImpersonateNamedPipeClient")

// caller returns the rights of who has written to a pipe.
func caller(c net.Conn) (windows.Token, error) {
	p, ok := c.(interface{ Fd() uintptr })
	if !ok {
		return 0, errors.New("not a pipe")
	}
	type result struct {
		token windows.Token
		err   error
	}
	got := make(chan result)
	go func() {
		runtime.LockOSThread()
		if ok, _, err := impersonate.Call(p.Fd()); ok == 0 {
			runtime.UnlockOSThread()
			got <- result{err: err}
			return
		}
		var r result
		r.err = windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE, true, &r.token)
		// A thread that could not go back ends together with this function.
		if windows.RevertToSelf() == nil {
			runtime.UnlockOSThread()
		}
		got <- r
	}()
	r := <-got
	return r.token, r.err
}

// perform runs this program with the rights of token and returns its result.
func perform(token windows.Token, r request) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	args := append([]string{exe}, r.Args...)
	if r.File != nil {
		name := baseOf(args[4])
		if name == "" {
			return "", errors.New("bad request")
		}
		dir, err := closedDir()
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(dir)
		args[4] = filepath.Join(dir, name)
		if err := os.WriteFile(args[4], r.File, 0o600); err != nil {
			return "", err
		}
	}
	env, err := environment(token)
	if err != nil {
		return "", err
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return "", err
	}
	si := windows.StartupInfo{
		Desktop:    windows.StringToUTF16Ptr(`winsta0\default`), // that of the user
		Flags:      windows.STARTF_USESHOWWINDOW,
		ShowWindow: windows.SW_HIDE,
	}
	si.Cb = uint32(unsafe.Sizeof(si))
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	if err != nil {
		return "", err
	}
	var pi windows.ProcessInformation
	if err := windows.CreateProcessAsUser(token, windows.StringToUTF16Ptr(exe), line, nil, nil, false,
		windows.CREATE_UNICODE_ENVIRONMENT|windows.CREATE_NO_WINDOW, &env[0], windows.StringToUTF16Ptr(system), &si, &pi); err != nil {
		return "", err
	}
	windows.CloseHandle(pi.Thread)
	defer windows.CloseHandle(pi.Process)
	return await(pi.Process)
}

const closedName = "network-mesh-ask-"

// clearClosed removes the folders of a service that was ended in the middle.
func clearClosed() {
	windir, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return
	}
	left, _ := filepath.Glob(filepath.Join(windir, "Temp", closedName+"*"))
	for _, d := range left {
		os.RemoveAll(d) // of a link, only the link
	}
}

// closedDir makes a folder that only administrators can open.
func closedDir() (string, error) {
	windir, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return "", err
	}
	id, err := windows.GenerateGUID()
	if err != nil {
		return "", err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return "", err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	dir := filepath.Join(windir, "Temp", closedName+strings.Trim(id.String(), "{}"))
	return dir, windows.CreateDirectory(windows.StringToUTF16Ptr(dir), &sa)
}

// environment has the variables of the system and the folders of the user. The
// user's own variables stay out: any program can set them, and some would change
// what the administrator's part runs.
func environment(token windows.Token) ([]uint16, error) {
	vars, err := windows.Token(0).Environ(false)
	if err != nil {
		return nil, err
	}
	home, err := token.GetUserProfileDirectory()
	if err != nil {
		return nil, err
	}
	vars = append(vars, "USERPROFILE="+home, "APPDATA="+filepath.Join(home, "AppData", "Roaming"), "LOCALAPPDATA="+filepath.Join(home, "AppData", "Local"))
	var out []uint16
	for _, v := range vars {
		w, err := windows.UTF16FromString(v)
		if err != nil {
			return nil, err
		}
		out = append(out, w...)
	}
	return append(out, 0), nil
}
