package ovpn

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// Question is what the server or the key wants to know from the user.
type Question struct {
	Kind string `json:"kind"` // "login", "key", "proxy", "code" or "page"
	User string `json:"user,omitempty"`
	// Text is the server's own question for a code, or the address of a page.
	Text string `json:"text,omitempty"`
	Echo bool   `json:"echo,omitempty"` // the code may be seen
	// Code means that a login needs a code too, which Text asks for.
	Code  bool `json:"code,omitempty"`
	Wrong bool `json:"wrong,omitempty"` // the last answer was refused
	// Saved means that the password is known and only the code is missing.
	Saved bool `json:"saved,omitempty"`
}

// Answer is what the user says to it.
type Answer struct {
	User     string `json:"user"`
	Password string `json:"password"`
	Code     string `json:"code"`
	Remember bool   `json:"remember"`
}

// Status is the state of a connection.
type Status struct {
	On bool `json:"on"`
	// Phase is OpenVPN's word for what it is doing, such as "AUTH" or "WAIT".
	Phase    string    `json:"phase,omitempty"`
	Question *Question `json:"question,omitempty"`
	Error    string    `json:"error,omitempty"` // why the engine has ended
}

// Session is one connection. It outlives the engine, which may have to start
// again, for example after a wrong password of the key.
type Session struct {
	// Remember keeps a login that has worked, or forgets it if it is empty.
	Remember func(Login)

	mu       sync.Mutex
	status   Status
	conn     net.Conn
	queue    []string // the engine takes one command at a time
	busy     bool
	login    Login
	keep     bool
	kept     bool
	badLogin bool
	badKey   bool
	dynamic  string // the server's token of a question for a code
	need     string // what the engine is waiting for
}

// NewSession starts with what has been remembered.
func NewSession(known Login, remember func(Login)) *Session {
	return &Session{Remember: remember, login: known, kept: known != Login{}}
}

func (s *Session) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// Saved reports whether a login is remembered.
func (s *Session) Saved() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.kept
}

// Forget drops what is remembered.
func (s *Session) Forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keep, s.kept = false, false
	if s.Remember != nil {
		s.Remember(Login{})
	}
}

// send runs under the lock.
func (s *Session) send(cmd string) {
	s.queue = append(s.queue, cmd)
	s.next()
}

func (s *Session) next() {
	if s.busy || len(s.queue) == 0 || s.conn == nil {
		return
	}
	s.busy = true
	cmd := s.queue[0]
	s.queue = s.queue[1:]
	s.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(s.conn, cmd+"\n") // an error ends the reader too
}

func arg(v string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", "", "\r", "").Replace(v) + `"`
}

func b64(v string) string { return base64.StdEncoding.EncodeToString([]byte(v)) }

// Talk leads the engine through a connection until it ends. password is the one
// of its management interface.
func (s *Session) Talk(conn net.Conn, password string) {
	s.mu.Lock()
	s.conn, s.queue, s.busy = conn, nil, false
	s.status = Status{Phase: "START"}
	io.WriteString(conn, password+"\n")
	s.mu.Unlock()
	in := bufio.NewScanner(conn)
	in.Buffer(nil, 1<<20)
	for in.Scan() {
		l := strings.TrimSuffix(in.Text(), "\r")
		// The question for the password stands without the end of a line.
		l = strings.TrimPrefix(l, "ENTER PASSWORD:")
		s.mu.Lock()
		s.heard(l)
		s.mu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	conn.Close()
	s.conn, s.need = nil, ""
	s.status.On, s.status.Question, s.status.Phase = false, nil, ""
}

func (s *Session) heard(l string) {
	what, rest, _ := strings.Cut(l, ":")
	switch what {
	case "SUCCESS", "ERROR":
		if strings.HasPrefix(rest, " password is correct") {
			s.send("state on")
			return
		}
		s.busy = false
		s.next()
	case ">HOLD":
		s.send("hold release")
	case ">FATAL":
		s.status.Error = strings.TrimSpace(rest)
	case ">STATE":
		f := strings.Split(rest, ",")
		if len(f) < 2 {
			return
		}
		s.status.Phase = f[1]
		if s.status.On = f[1] == "CONNECTED"; s.status.On {
			s.connected()
		}
	case ">PASSWORD":
		s.password(rest)
	case ">INFOMSG":
		s.info(rest)
	}
}

func (s *Session) connected() {
	s.status.Question, s.need, s.dynamic = nil, "", ""
	s.badLogin, s.badKey = false, false
	if s.keep {
		s.keep, s.kept = false, true
		if s.Remember != nil {
			s.Remember(s.login)
		}
	}
}

func (s *Session) info(rest string) {
	kind, rest, _ := strings.Cut(rest, ":")
	switch kind {
	case "WEB_AUTH":
		_, rest, _ = strings.Cut(rest, ":") // flags
		fallthrough
	case "OPEN_URL":
		if strings.HasPrefix(rest, "https://") || strings.HasPrefix(rest, "http://") {
			s.status.Question = &Question{Kind: "page", Text: rest}
		}
	case "CR_TEXT":
		flags, text, _ := strings.Cut(rest, ":")
		s.need = "cr"
		s.status.Question = &Question{Kind: "code", Text: text, Echo: strings.Contains(flags, "E")}
	}
}

// between returns what stands between the first pair of quotes.
func between(l string) (in, rest string) {
	_, l, _ = strings.Cut(l, "'")
	in, rest, _ = strings.Cut(l, "'")
	return
}

func (s *Session) password(rest string) {
	what, more := between(rest)
	switch {
	case strings.HasPrefix(rest, "Verification Failed"):
		if what == "Private Key" {
			s.badKey = true
			return
		}
		if what != "Auth" {
			return
		}
		reason, _ := between(more)
		if s.dynamic = ""; strings.HasPrefix(reason, "CRV1:") {
			s.dynamic = reason // not a refusal, but the next question
		} else {
			s.badLogin = true
		}
	case strings.HasPrefix(rest, "Need '"):
		s.need = what
		switch what {
		case "Auth":
			s.askLogin(more)
		case "Private Key":
			if s.login.Key != "" && !s.badKey {
				s.answerKey(s.login.Key)
				return
			}
			s.status.Question = &Question{Kind: "key", Wrong: s.badKey}
		default: // a proxy
			s.status.Question = &Question{Kind: "proxy", Text: what}
		}
	}
}

func (s *Session) askLogin(more string) {
	q := &Question{Kind: "login", User: s.login.User, Wrong: s.badLogin}
	if s.dynamic != "" { // CRV1:flags:state:user:text
		f := strings.SplitN(s.dynamic, ":", 5)
		if len(f) == 5 {
			if user, err := base64.StdEncoding.DecodeString(f[3]); err == nil && len(user) > 0 {
				s.login.User = string(user)
			}
			q = &Question{Kind: "code", Text: f[4], Echo: strings.Contains(f[1], "E")}
			if !strings.Contains(f[1], "R") { // a notice that wants no answer
				s.status.Question = q
				s.answerLogin("CRV1::" + f[2] + "::")
				return
			}
			s.status.Question = q
			return
		}
	}
	known := s.login.User != "" && s.login.Password != "" && !s.badLogin
	if _, sc, ok := strings.Cut(more, "SC:"); ok { // SC:echo,text
		echo, text, _ := strings.Cut(sc, ",")
		// The second bit says how to join the two, which newer servers send.
		q.Code, q.Text, q.Echo, q.Saved = true, text, echo == "1" || echo == "3", known
		if echo == "2" || echo == "3" {
			s.need = "Auth+"
		}
		s.status.Question = q
		return
	}
	if known {
		s.answerLogin(s.login.Password)
		return
	}
	s.status.Question = q
}

func (s *Session) answerLogin(password string) {
	s.send(`username "Auth" ` + arg(s.login.User))
	s.send(`password "Auth" ` + arg(password))
}

func (s *Session) answerKey(password string) {
	s.send(`password "Private Key" ` + arg(password))
}

// Answer passes the user's words on.
func (s *Session) Answer(a Answer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	q := s.status.Question
	if q == nil || s.conn == nil || q.Kind == "page" {
		return fmt.Errorf("nothing was asked")
	}
	switch q.Kind {
	case "key":
		s.login.Key, s.badKey = a.Password, false
		s.keep = a.Remember
		s.answerKey(a.Password)
	case "login":
		if !q.Saved {
			s.login.User, s.login.Password, s.badLogin = a.User, a.Password, false
			s.keep = a.Remember || s.keep
		}
		switch {
		case q.Code && s.need == "Auth+":
			s.answerLogin(s.login.Password + a.Code)
		case q.Code:
			s.answerLogin("SCRV1:" + b64(s.login.Password) + ":" + b64(a.Code))
		default:
			s.answerLogin(s.login.Password)
		}
	case "code":
		if s.need == "cr" {
			s.send("cr-response " + b64(a.Code))
			break
		}
		f := strings.SplitN(s.dynamic, ":", 5)
		s.answerLogin("CRV1::" + f[2] + "::" + a.Code)
		s.dynamic = ""
	case "proxy":
		s.send("username " + arg(q.Text) + " " + arg(a.User))
		s.send("password " + arg(q.Text) + " " + arg(a.Password))
	}
	s.status.Question = nil
	return nil
}

// Stop asks the engine to say goodbye and end.
func (s *Session) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil {
		s.busy = false // whatever it was doing
		s.queue = nil
		s.send("signal SIGTERM")
	}
}

// Reconnect has the engine connect anew, for example after the computer slept.
func (s *Session) Reconnect() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.On {
		s.send("signal SIGUSR1")
	}
}

// Fail notes why the engine could not even start.
func (s *Session) Fail(why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.Error == "" {
		s.status.Error = why
	}
}

// WrongKey reports whether the engine has ended because of the password of the
// key, so that it is worth asking again.
func (s *Session) WrongKey() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.badKey
}
