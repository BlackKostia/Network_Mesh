package vpn

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/tailscale/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"network-mesh/internal/config"
	"network-mesh/internal/ovpn"
	"network-mesh/internal/steer"
)

const (
	openvpnPipe = `\\.\pipe\NetworkMeshOpenVPN-`
	// Reading and writing without the right to stand in for the service, which
	// GENERIC_WRITE has.
	pipeReadWrite = 0x12019b
)

// openvpnOrder is what the app wants from the service of a connection.
type openvpnOrder struct {
	Do     string       `json:"do"` // status, answer or forget
	Answer *ovpn.Answer `json:"answer,omitempty"`
}

type openvpnReply struct {
	Status ovpn.Status `json:"status"`
	Saved  bool        `json:"saved,omitempty"` // a login is remembered
	Error  string      `json:"error,omitempty"`
}

// serverIs reports whether a service is at the other end of a pipe, and not a
// program that only took its name.
func serverIs(c net.Conn, service string) bool {
	p, ok := c.(interface{ Fd() uintptr })
	if !ok {
		return false
	}
	var pid uint32
	if windows.GetNamedPipeServerProcessId(windows.Handle(p.Fd()), &pid) != nil {
		return false
	}
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(m)
	h, err := windows.OpenService(m, windows.StringToUTF16Ptr(service), windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return false
	}
	s := mgr.Service{Name: service, Handle: h}
	defer s.Close()
	st, err := s.Query()
	return err == nil && pid != 0 && st.ProcessId == pid
}

func (o ownOpenVPN) ask(order openvpnOrder) (a openvpnReply, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, err := winio.DialPipeAccess(ctx, openvpnPipe+o.key, pipeReadWrite)
	if err != nil {
		return a, err
	}
	defer c.Close()
	if !serverIs(c, o.service()) {
		return a, errUnknown
	}
	c.SetDeadline(time.Now().Add(3 * time.Second))
	if err := json.NewEncoder(c).Encode(order); err != nil {
		return a, err
	}
	if err := json.NewDecoder(io.LimitReader(c, 1<<20)).Decode(&a); err != nil {
		return a, err
	}
	if a.Error != "" {
		return a, errors.New(a.Error)
	}
	return a, nil
}

// Answer gives an OpenVPN connection what its server has asked for.
func Answer(id string, answer ovpn.Answer) error {
	m, name := split(id)
	o, ok := findOwnOpenVPN(name)
	if m != "ovpn" || !ok {
		return errUnknown
	}
	if _, err := o.ask(openvpnOrder{Do: "answer", Answer: &answer}); err != nil {
		return err
	}
	return o.outcome(nil)
}

// outcome waits until a connection is there, wants to know something or fails.
// It asks repair for help once if the driver is missing. A server that is
// silent for long is no error: the service keeps trying, and the list says so.
func (o ownOpenVPN) outcome(repair func() error) error {
	for range 100 {
		time.Sleep(250 * time.Millisecond)
		a, err := o.ask(openvpnOrder{Do: "status"})
		switch why := a.Status.Error; {
		case err != nil:
			if _, runs := state(o.service()); !runs {
				return &config.Error{Code: "vpn_failed"}
			}
		case a.Status.Question != nil && a.Status.Question.Wrong:
			return &config.Error{Code: "vpn_login"}
		case a.Status.On:
			if text, _ := os.ReadFile(o.log()); !addressElsewhere(string(text)) { // or the service is about to end it
				return nil
			}
		case a.Status.Question != nil:
			return nil
		case why != "" && ovpn.NoDriver(why) && repair != nil:
			o.end(svc.Stop)
			if err := repair(); err != nil {
				return err
			}
			repair = nil
		case why == sameAddress:
			return coded(errSameAddress)
		case why != "":
			return &config.Error{Code: "vpn_failed", Detail: why}
		}
	}
	return nil
}

// addressElsewhere reports whether the engine did not get its address because
// another adapter has it. The engine calls itself connected then, but nothing
// goes there, and its routes lead into the other adapter. If its own adapter
// still has the address, as after a crash, all is well.
func addressElsewhere(log string) bool {
	taken := ovpn.Taken(log)
	if len(taken) == 0 {
		return false
	}
	ifs, err := net.Interfaces()
	if err != nil {
		return true // nobody knows whose it is
	}
	for _, i := range ifs {
		addrs, err := i.Addrs()
		if err != nil {
			return true
		}
		for _, a := range addrs {
			p, ok := a.(*net.IPNet)
			if ok && slices.ContainsFunc(taken, func(t ovpn.Address) bool { return i.Index != t.Index && p.IP.Equal(net.ParseIP(t.IP)) }) {
				return true
			}
		}
	}
	return false
}

// ForgetLogin drops the login that a connection remembers.
func ForgetLogin(id string) error {
	m, name := split(id)
	o, ok := findOwnOpenVPN(name)
	if m != "ovpn" || !ok {
		return errUnknown
	}
	_, err := o.ask(openvpnOrder{Do: "forget"})
	return err
}

// The login is encrypted for this computer, and only the service and the
// administrator can open the file.
func saveLogin(path string, l ovpn.Login) error {
	if l == (ovpn.Login{}) {
		if err := os.Remove(path); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}, nil, nil, 0, nil, windows.CRYPTPROTECT_LOCAL_MACHINE|windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return writeWhole(path, unsafe.Slice(out.Data, out.Size))
}

func loadLogin(path string) (l ovpn.Login) {
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 {
		return l
	}
	var out windows.DataBlob
	if windows.CryptUnprotectData(&windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out) != nil {
		return l
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	json.Unmarshal(unsafe.Slice(out.Data, out.Size), &l)
	return l
}

// RunOpenVPN is the service of one connection.
func RunOpenVPN(key string) error {
	if !nameRE.MatchString(key) {
		return errUnknown
	}
	o := ownOpenVPN{key: key}
	return svc.Run(o.service(), &leader{own: o, quit: make(chan struct{})})
}

// leader runs the engine for one connection.
type leader struct {
	own     ownOpenVPN
	session *ovpn.Session
	quit    chan struct{}
	fresh   bool // the user has just turned it on
	was     bool // it has been connected since
	runs    int
}

func (l *leader) state(name string) string { return l.own.dir("state", name) }

func (l *leader) Execute(args []string, req <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	const accepts = svc.AcceptStop | svc.AcceptShutdown | svc.AcceptPowerEvent
	mark := l.state("on")
	if l.fresh = len(args) > 1 && args[1] == "on"; l.fresh {
		if err := os.WriteFile(mark, nil, 0o600); err != nil {
			return false, 5
		}
	} else if !exists(mark) {
		st <- svc.Status{State: svc.Running, Accepts: accepts}
		return false, 0 // it was off
	}
	l.session = ovpn.NewSession(loadLogin(l.state("login")), func(x ovpn.Login) { saveLogin(l.state("login"), x) })
	ln, err := winio.ListenPipe(openvpnPipe+l.own.key, &winio.PipeConfig{
		SecurityDescriptor: fmt.Sprintf("D:P(A;;GA;;;OW)(A;;GA;;;SY)(A;;GA;;;BA)(A;;%#x;;;IU)", pipeReadWrite),
	})
	if err != nil {
		return false, 6
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go l.serve(c)
		}
	}()
	st <- svc.Status{State: svc.Running, Accepts: accepts}
	done := make(chan struct{})
	go func() { l.lead(); close(done) }()
	end := sync.OnceFunc(func() {
		st <- svc.Status{State: svc.StopPending, WaitHint: 20000}
		close(l.quit)
	})
	for {
		select {
		case <-done:
			return false, 0
		case r := <-req:
			switch r.Cmd {
			case svc.Interrogate:
				st <- r.CurrentStatus
			case svc.Stop: // the user
				os.Remove(mark)
				end()
			case svc.Shutdown, pauseService: // it comes back
				end()
			case svc.PowerEvent:
				const resumed = 0x12 // PBT_APMRESUMEAUTOMATIC
				if r.EventType == resumed {
					l.session.Reconnect()
				}
			}
		}
	}
}

func (l *leader) serve(c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	var o openvpnOrder
	if json.NewDecoder(io.LimitReader(c, 1<<16)).Decode(&o) != nil {
		return
	}
	var err error
	switch o.Do {
	case "status":
	case "answer":
		if err = errUnknown; o.Answer != nil {
			err = l.session.Answer(*o.Answer)
		}
	case "forget":
		l.session.Forget()
	default:
		err = errUnknown
	}
	a := openvpnReply{Status: l.session.Status(), Saved: l.session.Saved()}
	if err != nil {
		a.Error = err.Error()
	}
	json.NewEncoder(c).Encode(a)
}

// pause waits, but not longer than the service lives.
func (l *leader) pause(d time.Duration) (goOn bool) {
	select {
	case <-l.quit:
		return false
	case <-time.After(d):
		return true
	}
}

// lead starts the engine again and again until the connection is turned off.
func (l *leader) lead() {
	l.dropOrphan()
	for try := 0; l.pause(0); try++ {
		old := exists(l.state("old"))
		err := l.once(old)
		if !l.pause(0) {
			return
		}
		text, _ := os.ReadFile(l.own.log())
		if ovpn.TooOld(string(text)) && !old {
			os.WriteFile(l.state("old"), nil, 0o600)
			continue
		}
		if errors.Is(err, errSameAddress) && try == 0 && l.pause(2*time.Second) {
			continue // it may have been its own from before
		}
		if l.session.WrongKey() {
			continue // which asks again
		}
		if l.fresh && !l.was {
			// The user is looking, so say what is wrong instead of trying on.
			why := ovpn.Reason(string(text))
			if err != nil {
				why = err.Error()
			}
			if why == "" {
				why = "OpenVPN has ended"
			}
			l.session.Fail(why)
			os.Remove(l.state("on"))
			l.pause(20 * time.Second)
			return
		}
		if l.was {
			l.was, l.fresh, try = false, false, 0
		}
		if !l.pause(min(time.Minute, time.Duration(try+1)*5*time.Second)) {
			return
		}
	}
}

// dropOrphan ends an engine whose service has crashed.
func (l *leader) dropOrphan() {
	b, err := os.ReadFile(l.state("pid"))
	if err != nil {
		return
	}
	os.Remove(l.state("pid"))
	if pid, err := strconv.ParseUint(string(b), 10, 32); err == nil {
		endEngine(uint32(pid))
	}
}

func endEngine(pid uint32) {
	if !strings.EqualFold(steer.Path(pid), steer.Real(openvpnExe())) {
		return
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	windows.TerminateProcess(h, 1)
	windows.WaitForSingleObject(h, 5000)
}

// once runs the engine until it ends.
func (l *leader) once(old bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c, err := winio.DialPipeAccessImpLevel(ctx, `\\.\pipe\openvpn`+openvpnInstance+`\service`, windows.GENERIC_READ|windows.GENERIC_WRITE, winio.PipeImpLevelImpersonation)
	if err != nil {
		return fmt.Errorf("OpenVPN's service: %w", err)
	}
	defer c.Close()
	if !serverIs(c, openvpnBase) { // before it gets anything
		return errors.New("OpenVPN's service is another one")
	}
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	port := free.Addr().(*net.TCPAddr).Port
	free.Close()
	secret := make([]byte, 16)
	rand.Read(secret) // never fails
	password := hex.EncodeToString(secret)
	file, logTo := openvpnConf, "--log"
	if old {
		file = openvpnOld
	}
	if l.runs++; l.runs > 1 {
		logTo = "--log-append"
	}
	// The log is first, or an error in the file would not be in it.
	line := windows.ComposeCommandLine([]string{logTo, l.own.log(), "--config", file, "--verb", "3",
		"--management", "127.0.0.1", strconv.Itoa(port), "stdin", "--management-query-passwords", "--management-hold", "--management-signal",
		"--auth-retry", "interact", "--setenv", "IV_SSO", "openurl,webauth,crtext"})
	var msg []byte
	for _, part := range []string{l.own.dir(), line, password + "\n"} {
		for _, u := range windows.StringToUTF16(part) { // each with a zero at the end
			msg = append(msg, byte(u), byte(u>>8))
		}
	}
	c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write(msg); err != nil {
		return err
	}
	said, err := readMessage(c, 20*time.Second)
	if err != nil {
		return fmt.Errorf("OpenVPN's service: %w", err)
	}
	f := strings.Split(said, "\n")
	pid := uint64(0)
	if len(f) > 1 && f[0] == "0x00000000" {
		pid, _ = strconv.ParseUint(strings.TrimPrefix(f[1], "0x"), 16, 32)
	}
	if pid == 0 {
		return errors.New("OpenVPN's service: " + strings.Join(f, " "))
	}
	os.WriteFile(l.state("pid"), []byte(strconv.FormatUint(pid, 10)), 0o600)
	defer os.Remove(l.state("pid"))
	// The service closes the pipe when the engine has ended and its routes are gone.
	var failed string
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for {
			s, err := readMessage(c, 0)
			if err != nil {
				return
			}
			failed = strings.Join(strings.Split(s, "\n")[1:], " ")
		}
	}()
	talked, fallback, same := make(chan struct{}), false, false
	go func() { // the way out, whatever the engine is doing
		select {
		case <-ended:
			return
		case <-l.quit:
		}
		for range 12 {
			l.session.Stop()
			select {
			case <-ended:
				return
			case <-time.After(time.Second):
			}
		}
		endEngine(uint32(pid))
	}()
	go func() {
		defer close(talked)
		for {
			if m, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second); err == nil {
				if isEngine(m, uint32(pid)) {
					l.session.Talk(m, password)
					return
				}
				m.Close()
			}
			select {
			case <-ended:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()
	for {
		select {
		case <-ended:
			select {
			case <-talked:
			case <-time.After(5 * time.Second): // OpenVPN's service has died
				endEngine(uint32(pid))
				<-talked
			}
			if same {
				return errSameAddress
			}
			if text, _ := os.ReadFile(l.own.log()); len(text) == 0 && failed != "" {
				return errors.New(failed)
			}
			return nil
		case <-time.After(250 * time.Millisecond):
			if !same && !l.was && l.session.Status().On {
				if text, _ := os.ReadFile(l.own.log()); addressElsewhere(string(text)) {
					same = true
					l.session.Stop()
				}
			}
			if same {
				continue
			}
			if l.was = l.was || l.session.Status().On; l.was || old || fallback {
				continue
			}
			if text, _ := os.ReadFile(l.own.log()); ovpn.TooOld(string(text)) {
				fallback = true // or it would ask for another password
				l.session.Stop()
			}
		}
	}
}

// isEngine reports whether the engine is at the other end. Nobody else may hear
// a word, whoever was at this port first.
func isEngine(c net.Conn, pid uint32) bool {
	there, ok := c.RemoteAddr().(*net.TCPAddr)
	here, ok2 := c.LocalAddr().(*net.TCPAddr)
	if !ok || !ok2 {
		return false
	}
	end := func(a *net.TCPAddr) netip.AddrPort {
		p := a.AddrPort()
		return netip.AddrPortFrom(p.Addr().Unmap(), p.Port())
	}
	for range 10 {
		if owner := steer.Owner("tcp", end(there), end(here)); owner != 0 {
			return owner == pid
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

// readMessage reads one answer of OpenVPN's service.
func readMessage(c net.Conn, wait time.Duration) (string, error) {
	until := time.Time{}
	if wait > 0 {
		until = time.Now().Add(wait)
	}
	c.SetReadDeadline(until)
	b := make([]byte, 8192)
	n, err := c.Read(b)
	if err != nil {
		return "", err
	}
	u := make([]uint16, n/2)
	for i := range u {
		u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	return windows.UTF16ToString(u), nil
}
