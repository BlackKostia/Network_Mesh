// Package router controls the user's own router: it lists the devices that are
// connected to it and cuts single ones off from the internet. The router does
// the blocking; the user gives the password of its settings page.
package router

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	neturl "net/url"
	"slices"
	"strings"
	"sync"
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
	Password string `json:"password,omitempty"`
	// HostKey is the key that the router showed the first time, for SSH or for
	// HTTPS. Nobody signs the certificates of routers.
	HostKey string `json:"hostKey,omitempty"`
	// Base is where HTTPS worked. Then the password never goes over HTTP again,
	// because anybody in the network could make HTTPS fail.
	Base string `json:"base,omitempty"`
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
	Holds bool `json:"holds"` // connections that are open outlive the start of a pause
	IPv4  bool `json:"ipv4"`  // a pause does not cover IPv6
	// Unproven: whether a pause ends open connections and covers IPv6 was
	// neither read in the software of the router nor tried.
	Unproven bool `json:"unproven"`
	Send     bool `json:"send"`  // it is a Gateway
	VPN      bool `json:"vpn"`   // it is a Tunnel
	Sites    bool `json:"sites"` // it is a Journal
}

type kind struct {
	Traits
	user   string // the usual one
	detect func(ctx context.Context, w *web, l Login) bool
	open   func(ctx context.Context, w *web, l *Login) (Router, error)
}

var kinds = map[string]kind{
	"tplink":   {Traits{Whole: true, Unproven: true}, "admin", detectTPLink, openTPLink},
	"tpcgi":    {Traits{Holds: true, IPv4: true}, "admin", detectTPCGI, openTPCGI},
	"tprpm":    {Traits{User: true, IPv4: true}, "admin", detectTPRpm, openTPRpm},
	"unifi":    {Traits{Whole: true, User: true, Unproven: true}, "", detectUniFi, openUniFi},
	"linksys":  {Traits{Unproven: true}, "admin", detectLinksys, openLinksys},
	"xiaomi":   {Traits{Unproven: true}, "admin", detectXiaomi, openXiaomi},
	"mikrotik": {Traits{Timer: true, User: true, Unproven: true, Sites: true}, "admin", detectMikroTik, openMikroTik},
	"asus":     {Traits{User: true, Unproven: true, Sites: true}, "admin", detectASUS, openASUS},
	"keenetic": {Traits{User: true, Unproven: true}, "admin", detectKeenetic, openKeenetic},
	"openwrt":  {Traits{Timer: true, User: true, Send: true, VPN: true, Sites: true}, "root", detectOpenWrt, openOpenWrt},
	"netgear":  {Traits{Whole: true, User: true, Unproven: true}, "admin", detectNetgear, openNetgear},
	"fritzbox": {Traits{User: true, Unproven: true}, "", detectFritz, openFritz},
}

// Those that recognise a router for certain come before the vague ones.
var order = []string{"keenetic", "xiaomi", "tplink", "tpcgi", "tprpm", "linksys", "unifi", "asus", "fritzbox", "openwrt", "mikrotik", "netgear"}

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
	ErrUnknown  = &Error{Code: "rt_no_device"}
	errFull     = &Error{Code: "rt_full"}
	errKind     = &Error{Code: "rt_kind"}
	errHostKey  = &Error{Code: "rt_changed"}
	errNoHeader = &Error{Code: "rt_answer", Detail: "no header"}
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
	if l.Base != "" {
		w.base, w.secure, w.pin = l.Base, true, l.HostKey
	}
	r, err := k.open(ctx, w, l)
	if err != nil {
		w.close()
		var e *Error
		if w.secure && errors.As(err, &e) && e.Code == "rt_silent" && answers(ctx, port(l.Host, "80")) {
			return nil, &Error{Code: "rt_secure"}
		}
		return nil, err
	}
	if strings.HasPrefix(w.base, "https://") {
		l.Base, l.HostKey = w.base, w.keep()
	}
	return r, nil
}

func answers(ctx context.Context, addr string) bool {
	c, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp", addr)
	if err == nil {
		c.Close()
	}
	return err == nil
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
			return short(n)
		}
	}
	return ""
}

// short keeps a wrong or hostile answer from filling the window.
func short(s string) string {
	if r := []rune(s); len(r) > 80 {
		return string(r[:80])
	}
	return s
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
	host   string
	base   string
	secure bool // nothing goes over HTTP
	c      *http.Client

	mu   sync.Mutex
	pin  string // the only key to accept, if there is one
	seen string // the key of the last connection
}

// keep makes the key that the router showed the only one, and returns it.
func (w *web) keep() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.pin == "" {
		w.pin = w.seen
	}
	return w.pin
}

// tlsConfig takes any certificate, but only the same key as before.
func (w *web) tlsConfig() *tls.Config {
	c := &tls.Config{
		InsecureSkipVerify: true,
		MinVersion:         tls.VersionTLS10, // what old routers can do is still better than HTTP
		VerifyConnection: func(s tls.ConnectionState) error {
			h := sha256.Sum256(s.PeerCertificates[0].RawSubjectPublicKeyInfo)
			k := "SHA256:" + base64.RawStdEncoding.EncodeToString(h[:])
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.seen = k; w.pin != "" && w.pin != k {
				return errHostKey
			}
			return nil
		},
	}
	for _, x := range append(tls.CipherSuites(), tls.InsecureCipherSuites()...) {
		c.CipherSuites = append(c.CipherSuites, x.ID)
	}
	return c
}

// prefer moves to the first of the addresses that answers as the router does,
// so that a password that is not encrypted goes over HTTPS if there is any.
func (w *web) prefer(ctx context.Context, detect func(base string) bool, bases ...string) {
	if w.secure {
		return
	}
	for _, b := range bases {
		if u, err := neturl.Parse(b); err == nil && answers(ctx, port(u.Host, "443")) && detect(b) {
			w.base, w.secure = b, true
			return
		}
	}
}

func newWeb(host string) *web {
	jar, _ := cookiejar.New(nil)
	w := &web{host: host, base: "http://" + host}
	w.c = &http.Client{
		Timeout: 25 * time.Second, Jar: jar,
		Transport: &http.Transport{
			Proxy:           nil, // a password for the router must not leave the network
			DialContext:     (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			TLSClientConfig: w.tlsConfig(),
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return w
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
	if w.secure && !strings.HasPrefix(url, "https://") {
		return nil, &Error{Code: "rt_secure"}
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, odd("a bad address")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := w.c.Do(req)
	if err != nil {
		// Only the code: the error names the address, which can hold the key of
		// the session.
		if errors.Is(err, errHostKey) {
			return nil, errHostKey
		}
		if strings.Contains(err.Error(), "malformed HTTP response") {
			return nil, errNoHeader
		}
		return nil, &Error{Code: "rt_silent"}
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
