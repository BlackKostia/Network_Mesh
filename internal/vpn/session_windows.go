package vpn

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tailscale/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"network-mesh/internal/config"
	"network-mesh/internal/elevate"
)

// The settings of WireGuard hold keys, so Windows shows them to nobody but the
// system. For a change, the administrator starts a service that lives only as
// long as the user edits one connection. It reads and writes that connection
// and no other, and brings the old settings back if nobody confirms the new
// ones or if the app is gone. So one confirmation is enough for all of it.
//
// The installed program needs none for a change, see elevate.Quiet, but then
// such a session does not tell the keys. For them there is a session of another
// kind, which always needs a confirmation and does nothing else.
//
// The two talk through a pipe, which the app opens for its user and the system
// only. Each end makes sure that the other is a part of this program.

const (
	editPipe = `\\.\pipe\NetworkMeshEdit-`
	editIdle = 10 * time.Minute
	// endSession ends a session for the sake of another one. A change on trial is
	// undone in the running tunnel too, unlike after svc.Stop.
	endSession = svc.Cmd(128)
)

var pipeRE = regexp.MustCompile(`^[0-9a-f]{32}$`)

type order struct {
	Do       string    `json:"do"` // get, keys, save, keep or undo
	Settings *Settings `json:"settings,omitempty"`
}

type answer struct {
	Error    string    `json:"error,omitempty"`
	Code     string    `json:"code,omitempty"`
	Detail   string    `json:"detail,omitempty"`
	Settings *Settings `json:"settings,omitempty"`
	Keys     *Keys     `json:"keys,omitempty"`
	Trial    float64   `json:"trial,omitempty"` // the seconds until a change that nobody confirms is undone
}

func (a *answer) fail(err error) {
	a.Error = err.Error()
	var ce *config.Error
	if errors.As(coded(err), &ce) {
		a.Code, a.Detail = ce.Code, ce.Detail
	}
}

func (a answer) err() error {
	switch {
	case a.Code != "":
		return &config.Error{Code: a.Code, Detail: a.Detail}
	case a.Error != "":
		return errors.New(a.Error)
	}
	return nil
}

// session is the app's end.
type session struct {
	mu   sync.Mutex // one question at a time
	conn net.Conn
	in   *json.Decoder
	used time.Time
	dead bool
	all  bool         // the administrator has confirmed it, so it tells keys too
	ends atomic.Int64 // when a change on trial is undone, 0 if there is none
}

var (
	openMu    sync.Mutex // Windows asks about one thing at a time
	sessionMu sync.Mutex
	sessions  = map[string]*session{}
)

func sessionOf(id string) *session {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	return sessions[id]
}

func drop(id string, s *session) {
	s.dead = true
	s.ends.Store(0)
	s.conn.Close()
	sessionMu.Lock()
	defer sessionMu.Unlock()
	if sessions[id] == s {
		delete(sessions, id)
	}
}

// onlyKeys marks the session that tells the keys of a connection.
const onlyKeys = " keys"

// begun returns the session for a connection, or the one for its keys. If there
// is none, the administrator has to allow it.
func begun(key string) (*session, error) {
	openMu.Lock()
	defer openMu.Unlock()
	id, keys := strings.CutSuffix(key, onlyKeys)
	if s := sessionOf(key); s != nil {
		s.mu.Lock()
		// The service ends by itself a little later.
		fresh := !s.dead && time.Since(s.used) < editIdle-time.Minute
		if !fresh && !s.dead {
			drop(key, s)
		}
		s.mu.Unlock()
		if fresh {
			return s, nil
		}
	}
	exe, err := Program()
	if err != nil {
		return nil, err
	}
	me, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	b := make([]byte, 16)
	rand.Read(b) // never fails
	pipe := hex.EncodeToString(b)
	ln, err := winio.ListenPipe(editPipe+pipe, &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;SY)(A;;GA;;;" + me.User.Sid.String() + ")"})
	if err != nil {
		return nil, err
	}
	defer ln.Close()
	got := make(chan net.Conn, 1)
	go func() {
		defer close(got)
		if c, err := ln.Accept(); err == nil {
			got <- c
		}
	}()
	all := false
	if keys {
		_, err = elevate.Run(exe, "helper", "vpn", "keys", id, pipe)
	} else if _, done, qerr := elevate.Quietly("helper", "vpn", "edit", id, pipe); done {
		err = qerr
	} else {
		all = true
		_, err = elevate.Run(exe, "helper", "vpn", "editall", id, pipe)
	}
	if err != nil {
		return nil, err
	}
	var c net.Conn
	select {
	case c = <-got:
	case <-time.After(20 * time.Second):
		ln.Close()
		c = <-got // it may have come just now
	}
	if c == nil {
		return nil, &config.Error{Code: "vpn_session"}
	}
	if !elevate.Ours(c, windows.GetNamedPipeClientProcessId) {
		c.Close()
		return nil, &config.Error{Code: "vpn_session"}
	}
	s := &session{conn: c, in: json.NewDecoder(c), used: time.Now(), all: all}
	sessionMu.Lock()
	sessions[key] = s
	sessionMu.Unlock()
	return s, nil
}

// errGone means that the service had ended before the order, for example because
// the installer has stopped it. So a new one can have the order.
var errGone error = &config.Error{Code: "vpn_session"}

func (s *session) ask(id string, o order) (a answer, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dead {
		return a, errGone
	}
	s.conn.SetDeadline(time.Now().Add(4 * time.Minute)) // two restarts of a tunnel
	if json.NewEncoder(s.conn).Encode(o) != nil {
		drop(id, s)
		return a, errGone
	}
	if err = s.in.Decode(&a); err != nil {
		log.Printf("changing a VPN: %v", err)
		drop(id, s)
		return a, &config.Error{Code: "vpn_session"}
	}
	s.used = time.Now()
	s.ends.Store(0)
	if a.Trial > 0 {
		s.ends.Store(time.Now().Add(time.Duration(a.Trial * float64(time.Second))).UnixNano())
	}
	return a, a.err()
}

// subject is the connection that a session edits. Its text has everything that
// a change can touch.
type subject interface {
	read() (string, error)
	write(text string) error
	settings(text string) (Settings, error)
	// change puts new settings into the text.
	change(text string, s Settings) (string, error)
	// keep carries over into the text what may have changed on its own, see
	// SetOnly.
	keep(text, now string) string
	on() bool
	restart() error
	start() error
}

type wgSubject struct{ name string }

func (w wgSubject) read() (string, error)                  { return readWireGuard(w.name) }
func (w wgSubject) write(text string) error                { return writeWireGuard(w.name, text) }
func (w wgSubject) settings(text string) (Settings, error) { return settingsOf(w.name, text) }
func (w wgSubject) change(text string, s Settings) (string, error) {
	text, err := changed(w.name, text, s)
	if err == nil && isOnly(w.name) { // it may lead to the whole internet now
		text = onlyWireGuard(text, true)
	}
	return text, err
}
func (w wgSubject) restart() error { return restartWireGuard(w.name) }
func (w wgSubject) start() error   { return startWireGuard(w.name) }
func (w wgSubject) on() bool       { _, on := state(serviceOf(w.name)); return on }
func (w wgSubject) keep(text, now string) string {
	if s, err := settingsOf(w.name, now); err == nil {
		return onlyWireGuard(text, !s.WireGuard.PeerRoutes)
	}
	return text
}

// editing is a session's other end, which runs as the system.
type editing struct {
	subject
	pipe     string
	what     string // "edit", "keys", or "editall" for both
	before   string // the settings that surely worked, while a change is on trial
	trial    *time.Timer
	ends     time.Time
	fileOnly bool // whoever ends this wants no tunnel to start
}

func editingService(what, name string) string {
	if what == "keys" { // beside a change that may be on trial
		return editService + "keys$" + name
	}
	return editService + name
}

// openEditing is the administrator's part: it starts the service.
func openEditing(what, id, pipe string) error {
	m, name := split(id)
	service, key := editingService(what, name), name
	if o, ok := findOwnOpenVPN(name); m == "ovpn" && ok && what != "keys" {
		service, what, key = editService+"ovpn$"+o.key, "editovpn", o.key
	} else if m != "wg" || !nameRE.MatchString(name) || wireguardFile(name) == "" {
		return errUnknown
	}
	if !pipeRE.MatchString(pipe) {
		return errUnknown
	}
	exe, err := installed()
	if err != nil {
		return err
	}
	sm, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer sm.Disconnect()
	if there, _ := state(service); there { // of an app that is gone
		if err := errors.Join(endEditing(service, endSession), deleteService(service)); err != nil {
			return err
		}
		awaitGone(service)
	}
	s, err := sm.CreateService(service, exe, mgr.Config{DisplayName: "Network_Mesh settings of " + name, StartType: mgr.StartManual}, "vpnservice", what, key, pipe)
	if err != nil {
		return err
	}
	defer s.Close()
	// Windows removes it once it has ended.
	return errors.Join(s.Start(), s.Delete())
}

// endEditing waits until a session has ended. It may be bringing old settings
// back at the moment, which restarts a tunnel.
func endEditing(service string, how svc.Cmd) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(service)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	} else if err != nil {
		return err
	}
	defer s.Close()
	s.Control(how) // refused if it is ending already
	for range 600 {
		if st, err := s.Query(); err != nil || st.State == svc.Stopped {
			return err
		}
		time.Sleep(250 * time.Millisecond)
	}
	return windows.ERROR_TIMEOUT
}

func (e *editing) Execute(_ []string, req <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	st <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	defer func() {
		st <- svc.Status{State: svc.StopPending, WaitHint: 90000}
		e.undo() // nobody can confirm any more
	}()
	wait := 10 * time.Second
	c, err := winio.DialPipe(editPipe+e.pipe, &wait)
	if err != nil {
		return false, 1
	}
	defer c.Close()
	if !elevate.Ours(c, windows.GetNamedPipeServerProcessId) {
		return false, 1
	}
	orders, quit := make(chan order), make(chan struct{})
	defer close(quit)
	go func() {
		defer close(orders)
		for in := json.NewDecoder(c); ; {
			var o order
			if in.Decode(&o) != nil {
				return
			}
			select {
			case orders <- o:
			case <-quit:
				return
			}
		}
	}()
	e.trial = time.NewTimer(time.Hour)
	e.trial.Stop()
	idle := time.NewTimer(editIdle)
	for {
		select {
		case o, ok := <-orders:
			if !ok {
				return false, 0
			}
			a := e.obey(o)
			c.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if json.NewEncoder(c).Encode(a) != nil {
				return false, 0
			}
			idle.Reset(editIdle)
		case <-e.trial.C:
			e.undo()
		case <-idle.C:
			return false, 0
		case r := <-req:
			switch r.Cmd {
			case svc.Interrogate:
				st <- r.CurrentStatus
			case svc.Stop, svc.Shutdown: // the installer, or the computer
				e.fileOnly = true
				return false, 0
			case endSession:
				return false, 0
			}
		}
	}
}

func (e *editing) obey(o order) (a answer) {
	text, err := e.read()
	if (o.Do == "keys") != (e.what == "keys") && e.what != "editall" {
		err = errUnknown
	}
	if err == nil {
		switch o.Do {
		case "get":
			var s Settings
			s, err = e.settings(text)
			a.Settings = &s
		case "keys":
			var k Keys
			if w, ok := e.subject.(wgSubject); ok {
				k, err = keysOf(w.name, text)
			}
			a.Keys = &k
		case "save":
			if o.Settings == nil {
				err = errUnknown
				break
			}
			err = e.save(text, *o.Settings)
		case "keep":
			e.trial.Stop()
			e.before = ""
		case "undo":
			err = e.undo()
		default:
			err = errUnknown
		}
	}
	if err != nil {
		a = answer{}
		a.fail(err)
	}
	if e.before != "" {
		a.Trial = max(0.1, time.Until(e.ends).Seconds())
	}
	return a
}

// save changes the connection. If it is running, it starts again, and the
// change becomes a trial.
func (e *editing) save(text string, s Settings) error {
	after, err := e.change(text, s)
	if err != nil {
		return err
	}
	if now, err := e.settings(text); err == nil {
		if same, err := e.change(text, now); err == nil && same == after {
			return nil
		}
	}
	if err := e.write(after); err != nil {
		return err
	}
	if !e.on() {
		return nil
	}
	if e.before == "" {
		e.before = text
	}
	if err := e.restart(); err != nil {
		return &config.Error{Code: "vpn_reverted", Detail: errors.Join(err, e.restore(true)).Error()}
	}
	e.trial.Reset(TrialSeconds * time.Second)
	e.ends = time.Now().Add(TrialSeconds * time.Second)
	return nil
}

// undo brings back the settings from before a change that is not confirmed.
func (e *editing) undo() error {
	if e.before == "" {
		return nil
	}
	e.trial.Stop()
	return e.restore(e.on() && !e.fileOnly) // the user may have turned it off meanwhile
}

func (e *editing) restore(on bool) error {
	before := e.before
	e.before = ""
	now, err := e.read()
	if err != nil {
		return err // it is deleted
	}
	if err := e.write(e.keep(before, now)); err != nil || !on {
		return err
	}
	if e.on() {
		return e.restart()
	}
	return e.start()
}
