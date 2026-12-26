// Package router controls the user's own router: it lists the devices that are
// connected to it and cuts single ones off from the internet. The router does
// the blocking; the user gives the password of its settings page.
package router

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	neturl "net/url"
	"slices"
	"strings"
	"time"
)

// Login says which router it is and how to get in.
type Login struct {
	Kind string `json:"kind"`
	// Variant is the way of signing in that worked. Trying the others again
	// could lock the user out.
	Variant  string `json:"variant,omitempty"`
	Host     string `json:"host"` // an address, with a port if it is unusual
	User     string `json:"user,omitempty"`
	Password string `json:"password"`
	// HostKey is the SSH key that an OpenWrt router showed the first time.
	HostKey string `json:"hostKey,omitempty"`
}

// Client is a device that the router knows.
type Client struct {
	MAC     string `json:"mac"` // as aa:bb:cc:dd:ee:ff
	IP      string `json:"ip,omitempty"`
	Name    string `json:"name,omitempty"`
	Online  bool   `json:"online"`
	Blocked bool   `json:"blocked,omitempty"`
}

// Router is one that somebody has signed in to.
type Router interface {
	// Model is the name that the router gives itself. It may be empty.
	Model() string
	Clients(ctx context.Context) ([]Client, error)
	// Block cuts a device off. A router with Traits.Timer ends that itself at
	// until, unless until is zero. Undo is for Unblock and says how it was
	// before. Blocking a blocked device again sets the new time.
	Block(ctx context.Context, c Client, until time.Time) (undo string, err error)
	Unblock(ctx context.Context, c Client, undo string) error
	Close()
}

// Traits says what differs between the kinds.
type Traits struct {
	Timer bool `json:"timer"` // the router ends a pause itself
	Whole bool `json:"whole"` // a blocked device loses the home network too
	User  bool `json:"user"`  // signing in needs a user name
}

type kind struct {
	Traits
	user   string // the usual one
	detect func(ctx context.Context, w *web, l Login) bool
	open   func(ctx context.Context, w *web, l *Login) (Router, error)
}

var kinds = map[string]kind{
	"tplink":   {Traits{Whole: true}, "admin", detectTPLink, openTPLink},
	"xiaomi":   {Traits{}, "admin", detectXiaomi, openXiaomi},
	"mikrotik": {Traits{Timer: true, User: true}, "admin", detectMikroTik, openMikroTik},
	"asus":     {Traits{User: true}, "admin", detectASUS, openASUS},
	"keenetic": {Traits{User: true}, "admin", detectKeenetic, openKeenetic},
	"openwrt":  {Traits{Timer: true, User: true}, "root", detectOpenWrt, openOpenWrt},
	"netgear":  {Traits{Whole: true, User: true}, "admin", detectNetgear, openNetgear},
	"fritzbox": {Traits{User: true}, "", detectFritz, openFritz},
}

// Those that recognise a router for certain come before the vague ones.
var order = []string{"keenetic", "xiaomi", "tplink", "asus", "fritzbox", "openwrt", "mikrotik", "netgear"}

// Kinds lists the routers that can be controlled.
func Kinds() []string { return slices.Clone(order) }

// TraitsOf returns false for a kind that does not exist.
func TraitsOf(name string) (Traits, bool) { k, ok := kinds[name]; return k.Traits, ok }

// Error has a code that the window translates.
type Error struct{ Code, Detail string }

func (e *Error) Error() string {
	if e.Detail == "" {
		return e.Code
	}
	return e.Code + ": " + e.Detail
}

var (
	// ErrPassword must not lead to another try: many routers lock the user out
	// after a few.
	ErrPassword = &Error{Code: "rt_password"}
	// ErrRules is a router whose own list of blocked or allowed devices is off,
	// or allows only some. Blocking one device would change the others too.
	ErrRules = &Error{Code: "rt_rules"}
	// ErrIgnored is a router that said yes but did not do it.
	ErrIgnored = &Error{Code: "rt_ignored"}
	// ErrUnknown is a device that the router does not know now.
	ErrUnknown = &Error{Code: "rt_no_device"}
	errFull    = &Error{Code: "rt_full"}
	errKind    = &Error{Code: "rt_kind"}
	errHostKey = &Error{Code: "rt_changed"}
)

func odd(what string) error { return &Error{Code: "rt_answer", Detail: what} }

// Detect finds out what kind of router answers at host, without a password. It
// returns an empty name if it is none that can be controlled.
func Detect(ctx context.Context, host string) string {
	for _, name := range order {
		c, cancel := context.WithTimeout(ctx, 6*time.Second)
		w := newWeb(host)
		found := kinds[name].detect(c, w, Login{Host: host})
		w.close()
		cancel()
		if found {
			return name
		}
	}
	return ""
}

// Open signs in. It fills in what it learned about the login, which is to be
// kept.
func Open(ctx context.Context, l *Login) (Router, error) {
	k, ok := kinds[l.Kind]
	if !ok {
		return nil, errKind
	}
	if l.User == "" {
		l.User = k.user
	}
	w := newWeb(l.Host)
	r, err := k.open(ctx, w, l)
	if err != nil {
		w.close()
		return nil, err
	}
	return r, nil
}

// MAC brings an address to the form aa:bb:cc:dd:ee:ff, or returns "".
func MAC(s string) string {
	m, err := net.ParseMAC(strings.TrimSpace(s))
	if err != nil || len(m) != 6 || m.String() == "00:00:00:00:00:00" {
		return ""
	}
	return m.String()
}

// dashed is the form that TP-Link uses.
func dashed(mac string) string { return strings.ToUpper(strings.ReplaceAll(mac, ":", "-")) }

func validIP(s string) string {
	if ip := net.ParseIP(s); ip == nil || ip.IsUnspecified() {
		return ""
	}
	return s
}

func named(names ...string) string {
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" && !strings.EqualFold(n, "unknown") && n != "*" {
			return n
		}
	}
	return ""
}

func find(list []Client, mac string) (Client, bool) {
	i := slices.IndexFunc(list, func(c Client) bool { return c.MAC == mac })
	if i < 0 {
		return Client{}, false
	}
	return list[i], true
}

// web talks to the pages of one router and to nothing else.
type web struct {
	host string
	base string
	c    *http.Client
}

func newWeb(host string) *web {
	jar, _ := cookiejar.New(nil)
	return &web{host: host, base: "http://" + host, c: &http.Client{
		Timeout: 25 * time.Second, Jar: jar,
		Transport: &http.Transport{
			Proxy:       nil, // a password for the router must not leave the network
			DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			// Routers have certificates that nobody signed. HTTPS still hides the
			// password from others in the network who only listen.
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (w *web) close() { w.c.CloseIdleConnections() }

type answer struct {
	status int
	header http.Header
	body   []byte
}

func (a *answer) json(v any) error {
	if err := json.Unmarshal(a.body, v); err != nil {
		return odd("no JSON")
	}
	return nil
}

// do sends a request. The headers are pairs of name and value.
func (w *web) do(ctx context.Context, method, url string, body []byte, headers ...string) (*answer, error) {
	a, err := w.once(ctx, method, url, body, headers...)
	if err != nil || a.status < 300 || a.status >= 400 || strings.HasPrefix(url, "http") || !strings.HasPrefix(w.base, "http://") {
		return a, err
	}
	// The router wants HTTPS. Go there only if it is the same router.
	to, err := neturl.Parse(a.header.Get("Location"))
	if err != nil || to.Scheme != "https" || to.Hostname() != strings.Split(w.host, ":")[0] {
		return a, nil
	}
	w.base = "https://" + to.Host
	return w.once(ctx, method, url, body, headers...)
}

func (w *web) once(ctx context.Context, method, url string, body []byte, headers ...string) (*answer, error) {
	if !strings.HasPrefix(url, "http") {
		url = w.base + url
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := w.c.Do(req)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) || errors.Is(err, io.EOF) {
			return nil, &Error{Code: "rt_silent"}
		}
		return nil, fmt.Errorf("router: %w", err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, &Error{Code: "rt_silent"}
	}
	return &answer{res.StatusCode, res.Header, b}, nil
}

const (
	formType = "application/x-www-form-urlencoded"
	jsonType = "application/json"
)
