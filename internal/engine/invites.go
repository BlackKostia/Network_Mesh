package engine

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	mrand "math/rand/v2"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
	"tailscale.com/tsnet"

	"network-mesh/internal/config"
)

// InviteState is an invitation with its live status.
type InviteState struct {
	config.Invite
	LinkState        // the state can also be expired
	URL       string `json:"url,omitempty"` // empty while the way for guests is down
	// Service is the address that a guest of a tcp invitation uses.
	Service string `json:"service,omitempty"`
}

// place is where guests knock.
type place struct {
	conn    *conn // nil for a network of the computer
	ip      netip.Addr
	name    string
	public  bool
	listens func(port uint16) (net.Listener, error)
}

// placeLocked finds the way for guests, if it is up.
func (m *Manager) placeLocked(v config.Invite) (place, bool) {
	id, public := strings.CutPrefix(v.Via, config.PublicPrefix)
	if sys, ok := systemSide(id, 0); ok {
		ips := sys.listenIPs()
		if len(ips) == 0 {
			return place{}, false
		}
		return place{ip: ips[0], name: ips[0].String(), listens: func(port uint16) (net.Listener, error) {
			return net.Listen("tcp", netip.AddrPortFrom(ips[0], port).String())
		}}, true
	}
	c := m.conns[id]
	if c == nil {
		return place{}, false
	}
	st, ok := c.running()
	if !ok {
		return place{}, false
	}
	p := place{conn: c, ip: st.TailscaleIPs[0], name: st.TailscaleIPs[0].String(), public: public}
	if st.Self != nil && st.Self.DNSName != "" && (public || st.CurrentTailnet != nil && st.CurrentTailnet.MagicDNSEnabled) {
		p.name = normalizeHost(st.Self.DNSName)
	}
	p.listens = func(port uint16) (net.Listener, error) {
		if public {
			return c.srv.ListenFunnel("tcp", fmt.Sprintf(":%d", port), tsnet.FunnelOnly())
		}
		return c.srv.Listen("tcp", fmt.Sprintf(":%d", port))
	}
	return p, true
}

func (p place) url(v config.Invite) string {
	host := net.JoinHostPort(p.name, fmt.Sprint(v.ListenPort))
	if !p.public {
		return "http://" + host + "/i/" + v.Token
	}
	return "https://" + strings.TrimSuffix(host, ":443") + "/i/" + v.Token
}

func (m *Manager) invitesLocked() []InviteState {
	out := []InviteState{}
	for _, v := range m.cfg.Invites {
		s := InviteState{Invite: v, LinkState: LinkState{State: "expired"}}
		if time.Now().Before(v.Expires) {
			s.LinkState = m.linkStateLocked("i:"+v.ID, true, v.Net)
			if p, ok := m.placeLocked(v); ok {
				s.URL = p.url(v)
				if v.Kind == config.InviteTCP {
					s.Service = net.JoinHostPort(p.name, fmt.Sprint(v.ListenPort+1))
				}
			}
		}
		out = append(out, s)
	}
	return out
}

// Invite creates an invitation, or changes the name and the end of one.
func (m *Manager) Invite(v config.Invite) (string, error) {
	if !v.Expires.After(time.Now()) || time.Until(v.Expires) > config.MaxInvite {
		return "", &config.Error{Code: "bad_expires"}
	}
	err := m.Update(func(c *config.Config) error {
		if v.ID != "" {
			i := slices.IndexFunc(c.Invites, func(o config.Invite) bool { return o.ID == v.ID })
			if i < 0 {
				return &config.Error{Code: "not_found"}
			}
			c.Invites[i].Name, c.Invites[i].Expires = v.Name, v.Expires
			return nil
		}
		v.ID, v.Token, v.Guests = config.NewID(), rand.Text(), nil
		_, public := strings.CutPrefix(v.Via, config.PublicPrefix)
		free := func(p uint16) bool {
			return !slices.ContainsFunc(c.Invites, func(o config.Invite) bool {
				return o.Via == v.Via && (o.ListenPort == p || o.ListenPort == p+1 || o.ListenPort == p-1)
			})
		}
		if public {
			i := slices.IndexFunc(config.PublicPorts, func(p uint16) bool {
				return !slices.ContainsFunc(c.Invites, func(o config.Invite) bool { return o.Via == v.Via && o.ListenPort == p })
			})
			if i < 0 {
				return &config.Error{Code: "public_full"}
			}
			v.ListenPort = config.PublicPorts[i]
		} else {
			for v.ListenPort = 0; v.ListenPort == 0 || !free(v.ListenPort) || !unused(v.ListenPort); {
				v.ListenPort = 20000 + uint16(mrand.IntN(10000))*2
			}
		}
		c.Invites = append(c.Invites, v)
		return nil
	})
	return v.ID, err
}

// InviteQR is a picture of the link, as a data URL.
func (m *Manager) InviteQR(id string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range m.cfg.Invites {
		if v.ID != id {
			continue
		}
		p, ok := m.placeLocked(v)
		if !ok {
			return "", ErrOffline
		}
		b, err := qrcode.Encode(p.url(v), qrcode.Medium, 480)
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b), err
	}
	return "", &config.Error{Code: "not_found"}
}

// unused reports whether no program of this computer listens on p or the next.
func unused(p uint16) bool {
	for _, p := range []uint16{p, p + 1} {
		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", p))
		if err != nil {
			return false
		}
		ln.Close()
	}
	return true
}

func (m *Manager) ensureInviteLocked(v config.Invite, ensure func(key, sig string, conns []*conn, start func(ctx context.Context, l *link) error)) {
	if !time.Now().Before(v.Expires) {
		return
	}
	at, ok := m.placeLocked(v)
	if !ok {
		return
	}
	target := side{m: m, net: v.Net}
	var conns []*conn
	if at.conn != nil {
		conns = append(conns, at.conn)
	}
	if s, ok := systemSide(v.Net, m.cfg.Settings.ProxyPort); ok {
		target.direct = s
	} else if c := m.conns[v.Net]; c != nil {
		target.direct = c
		conns = append(conns, c)
	}
	sig := fmt.Sprint(v.Kind, v.Net, v.Host, v.Port, v.TLS, v.Path, v.Via, v.ListenPort, v.Once, v.Expires.Unix(), at.name, at.ip)
	ensure("i:"+v.ID, sig, conns, func(ctx context.Context, l *link) error {
		ctx, cancel := context.WithDeadline(ctx, v.Expires)
		l.closers = append(l.closers, cancel)
		l.cnt.gate = m.gateLocked(v.ID)
		_, name := bridgeGate(config.Bridge{}, at.conn)
		l.cnt.gate.set(nil, name)
		s := &inviteServer{m: m, id: v.ID, at: at, target: target, cnt: l.cnt}
		if v.Kind == config.InviteTCP {
			ln, err := at.listens(v.ListenPort + 1)
			if err != nil {
				return err
			}
			l.own(ln)
			l.cnt.gate.set(s.admitted, name)
			go serveTCP(ctx, ln, func(ctx context.Context) (net.Conn, error) { return target.dial(ctx, "tcp", v.Host, v.Port) }, l.cnt)
		}
		if at.public {
			// This asks Tailscale's servers, so it must not hold everything up.
			go func() {
				ln, err := at.listens(v.ListenPort)
				m.mu.Lock()
				defer m.mu.Unlock()
				if err != nil {
					l.err = &config.Error{Code: "no_funnel", Detail: err.Error()}
				} else if ctx.Err() != nil {
					go ln.Close()
				} else {
					l.own(ln)
					s.serve(ctx, ln)
				}
			}()
			return nil
		}
		ln, err := at.listens(v.ListenPort)
		if err != nil {
			return err
		}
		l.own(ln)
		s.serve(ctx, ln)
		return nil
	})
}

// inviteServer answers the guests of one invitation.
type inviteServer struct {
	m      *Manager
	id     string
	at     place
	target side
	cnt    *counters
}

func (s *inviteServer) serve(ctx context.Context, ln net.Listener) {
	all := &tracked{Listener: ln, open: map[net.Conn]bool{}}
	srv := &http.Server{
		Handler: s, ReadHeaderTimeout: 20 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 1 << 18,
		ErrorLog: log.New(io.Discard, "", 0), BaseContext: func(net.Listener) context.Context { return ctx },
	}
	// Nothing that a guest has open may outlast the invitation.
	context.AfterFunc(ctx, func() { srv.Close(); all.closeAll() })
	go srv.Serve(all)
}

func (s *inviteServer) invite() (config.Invite, bool) {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	i := slices.IndexFunc(s.m.cfg.Invites, func(v config.Invite) bool { return v.ID == s.id })
	if i < 0 || !time.Now().Before(s.m.cfg.Invites[i].Expires) {
		return config.Invite{}, false
	}
	return s.m.cfg.Invites[i], true
}

// guest names a device: in a Tailscale network the same one can come with an
// IPv4 and an IPv6 address. Elsewhere there is only the address, which belongs
// to somebody else once this computer has moved to another Wi-Fi.
func (s *inviteServer) guest(ip netip.Addr) string {
	if s.at.conn != nil && !s.at.public {
		st, _ := s.at.conn.snapshot()
		if p := peerByIP(st, ip); p != nil {
			return config.AllowNode + string(p.ID)
		}
		// The list is a little old and does not have a device that has just come.
		// Under another name the guest would not be let in later.
		if lc, err := s.at.conn.srv.LocalClient(); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if who, err := lc.WhoIs(ctx, ip.String()); err == nil && who.Node != nil {
				return config.AllowNode + string(who.Node.StableID)
			}
		}
	}
	if s.at.conn == nil {
		return ip.String() + " at " + s.at.ip.String()
	}
	return ip.String()
}

func (s *inviteServer) admitted(ip netip.Addr) bool {
	v, ok := s.invite()
	return ok && slices.Contains(v.Guests, s.guest(ip))
}

const maxGuests = 64

// admit lets a guest in, unless somebody else has used an invitation for one.
func (s *inviteServer) admit(ip netip.Addr, v config.Invite) bool {
	g := s.guest(ip)
	if !v.Once && v.Kind == config.InviteWeb || slices.Contains(v.Guests, g) && v.Kind != config.InviteWeb {
		return true
	}
	return s.m.Update(func(c *config.Config) error {
		for i := range c.Invites {
			if o := &c.Invites[i]; o.ID == s.id {
				if v.Once && len(o.Guests) > 0 || len(o.Guests) >= maxGuests {
					return errors.New("used")
				}
				o.Guests = append(o.Guests, g)
				return nil
			}
		}
		return errors.New("gone")
	}) == nil
}

func (s *inviteServer) cookie() string { return "nm_" + s.id }

// pass is what a guest's browser keeps. It is not the token, so that the link
// cannot be taken from the browser, and it ends with the invitation.
func pass(v config.Invite) string {
	h := hmac.New(sha256.New, []byte(v.Token))
	h.Write([]byte("guest " + v.ID))
	return hex.EncodeToString(h.Sum(nil))
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func (s *inviteServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	v, ok := s.invite()
	if !ok {
		s.page(w, r, v, "over", http.StatusGone)
		return
	}
	c, _ := r.Cookie(s.cookie())
	known := v.Kind != config.InviteTCP && c != nil && same(c.Value, pass(v))
	token, link := strings.CutPrefix(r.URL.Path, "/i/")
	if v.Kind == config.InviteFile {
		if t, get := strings.CutSuffix(token, "/get"); get && known && same(t, v.Token) {
			s.sendFile(w, r, v)
			return
		}
		known = false // every page of it needs the link
	}
	switch {
	case link && same(token, v.Token):
	case known:
		s.proxy(w, r, v)
		return
	case link:
		s.page(w, r, v, "wrong", http.StatusNotFound)
		return
	default:
		s.page(w, r, v, "need", http.StatusForbidden)
		return
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	from := addrOf(addr(r.RemoteAddr))
	switch {
	case known:
	case r.Method == http.MethodPost || v.Kind == config.InviteWeb && !v.Once && r.Method == http.MethodGet:
		if o := r.Header.Get("Origin"); r.Method == http.MethodPost && o != "" && o != "null" && !strings.HasSuffix(o, "://"+r.Host) {
			s.page(w, r, v, "wrong", http.StatusForbidden)
			return
		}
		if !s.admit(from.Addr(), v) {
			s.page(w, r, v, "used", http.StatusGone)
			return
		}
		if v.Kind == config.InviteTCP {
			http.Redirect(w, r, r.URL.Path, http.StatusSeeOther)
			return
		}
		// Shown in the log, because every page is a new connection later.
		if rec, ok := s.cnt.gate.enter(from, netip.AddrPortFrom(s.at.ip, v.ListenPort)); ok {
			s.cnt.gate.leave(rec, nil)
		}
		http.SetCookie(w, &http.Cookie{Name: s.cookie(), Value: pass(v), Path: "/", Expires: v.Expires, HttpOnly: true, Secure: s.at.public, SameSite: http.SameSiteLaxMode})
		if v.Kind == config.InviteFile {
			http.Redirect(w, r, r.URL.Path+"/get", http.StatusSeeOther)
			return
		}
	case v.Kind == config.InviteTCP && s.admitted(from.Addr()):
		s.page(w, r, v, "open", http.StatusOK)
		return
	default:
		// Programs that preview links must not use the invitation up.
		what := "ask"
		if v.Kind == config.InviteFile {
			what = "file"
		}
		s.page(w, r, v, what, http.StatusOK)
		return
	}
	to := v.Path
	if to == "" || strings.HasPrefix(to, "//") {
		to = "/"
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

type addr string

func (addr) Network() string  { return "tcp" }
func (a addr) String() string { return string(a) }

// sendFile gives the guest the file. A download that broke off can go on.
func (s *inviteServer) sendFile(w http.ResponseWriter, r *http.Request, v config.Invite) {
	f, err := os.Open(filepath.Join(s.m.outbox(), v.File))
	if err != nil {
		s.page(w, r, v, "over", http.StatusGone)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": v.Name}))
	h.Set("Cache-Control", "no-store")
	http.ServeContent(&countedReply{w, s.cnt}, r, "", time.Time{}, f)
}

type countedReply struct {
	http.ResponseWriter
	cnt *counters
}

func (c *countedReply) Write(b []byte) (int, error) {
	n, err := c.ResponseWriter.Write(b)
	c.cnt.toPeer.Add(int64(n))
	return n, err
}

// proxy passes a request of a guest on to the site.
func (s *inviteServer) proxy(w http.ResponseWriter, r *http.Request, v config.Invite) {
	scheme, port := "http", ":80"
	if v.TLS {
		scheme, port = "https", ":443"
	}
	host := strings.TrimSuffix(net.JoinHostPort(v.Host, fmt.Sprint(v.Port)), port)
	site, own := scheme+"://"+host, "http://"+r.Host
	if s.at.public {
		own = "https://" + r.Host
	}
	rp := &httputil.ReverseProxy{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				ctx, cancel := context.WithTimeout(ctx, dialTimeout)
				defer cancel()
				c, err := s.target.dial(ctx, "tcp", v.Host, v.Port)
				s.cnt.setErr(err)
				if err != nil {
					return nil, err
				}
				return newCounted(c, s.cnt), nil
			},
			// Devices at home and at work often have a certificate of their own
			// making. The guest sees ours, and the way there is a private network.
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			// A connection must not outlive a change of the invitation.
			DisableKeepAlives: true, DisableCompression: true,
		},
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme, p.Out.URL.Host, p.Out.Host = scheme, host, host
			p.SetXForwarded()
			p.Out.Header.Set("X-Forwarded-Proto", strings.SplitN(own, ":", 2)[0])
			for _, h := range []string{"Origin", "Referer"} {
				if x, ok := strings.CutPrefix(p.Out.Header.Get(h), own); ok {
					p.Out.Header.Set(h, site+x)
				}
			}
			cookies := p.Out.Cookies()
			p.Out.Header.Del("Cookie")
			for _, c := range cookies {
				if !strings.HasPrefix(c.Name, "nm_") {
					p.Out.AddCookie(c)
				}
			}
		},
		ModifyResponse: func(res *http.Response) error {
			if l, err := url.Parse(res.Header.Get("Location")); err == nil && l.Host != "" && strings.EqualFold(strings.TrimSuffix(l.Host, port), host) {
				o, _ := url.Parse(own)
				l.Scheme, l.Host = o.Scheme, o.Host
				res.Header.Set("Location", l.String())
			}
			cookies := res.Cookies()
			res.Header.Del("Set-Cookie")
			for _, c := range cookies {
				c.Domain = ""
				if !s.at.public {
					c.Secure = false
					if c.SameSite == http.SameSiteNoneMode {
						c.SameSite = http.SameSiteLaxMode
					}
				}
				if text := c.String(); text != "" && !strings.HasPrefix(c.Name, "nm_") {
					res.Header.Add("Set-Cookie", text)
				}
			}
			res.Header.Del("Strict-Transport-Security") // it is about the site's own address
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			s.page(w, r, v, "down", http.StatusBadGateway)
		},
		ErrorLog: log.New(io.Discard, "", 0),
	}
	rp.ServeHTTP(w, r)
}

//go:embed invite.html
var inviteHTML string

var inviteTemplate = template.Must(template.New("").Parse(inviteHTML))

var inviteText = map[string]map[string][2]string{
	"uk": {
		"over":  {"Час запрошення вийшов", "Попросіть нове посилання в того, хто вас запросив."},
		"used":  {"Запрошення вже використано", "Воно було лише для одного гостя. Попросіть нове."},
		"need":  {"Потрібне запрошення", "Відкрийте посилання, яке вам надіслали, ще раз."},
		"wrong": {"Посилання не діє", "Перевірте, чи ви скопіювали його повністю."},
		"down":  {"Сервіс зараз не відповідає", "Можливо, пристрій вимкнено. Спробуйте за кілька хвилин."},
		"ask":   {"Вас запрошують", "Доступ відкриється лише для цього пристрою."},
		"open":  {"Доступ відкрито", "Під'єднайтеся своєю програмою за цією адресою:"},
		"file":  {"Вам надсилають файл", "Відкривайте файли лише від людей, яких знаєте."},
		"until": {"Діє до", "Відкрити"},
		"get":   {"", "Завантажити"},
	},
	"en": {
		"over":  {"The invitation has ended", "Ask the person who invited you for a new link."},
		"used":  {"The invitation has been used", "It was for one guest only. Ask for a new one."},
		"need":  {"You need an invitation", "Open the link that you received once more."},
		"wrong": {"The link does not work", "Check that you copied all of it."},
		"down":  {"The service does not answer now", "The device may be off. Try again in a few minutes."},
		"ask":   {"You are invited", "Access opens only for this device."},
		"open":  {"Access is open", "Connect to this address with your program:"},
		"file":  {"A file for you", "Open files only from people you know."},
		"until": {"Valid until", "Open"},
		"get":   {"", "Download"},
	},
}

func (s *inviteServer) page(w http.ResponseWriter, r *http.Request, v config.Invite, what string, code int) {
	lang := "en"
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Accept-Language")), "uk") {
		lang = "uk"
	}
	text := inviteText[lang]
	d := struct {
		Lang, Title, Text, Name, Service, Command, Until, Button string
		Expires                                                  int64
		Ask                                                      bool
	}{Lang: lang, Title: text[what][0], Text: text[what][1], Button: text["until"][1], Ask: what == "ask" || what == "file"}
	if what == "file" {
		d.Button = text["get"][1]
	}
	if d.Ask || what == "open" {
		d.Name, d.Until, d.Expires = v.Name, text["until"][0], v.Expires.UnixMilli()
	}
	if what == "open" {
		d.Service = net.JoinHostPort(s.at.name, fmt.Sprint(v.ListenPort+1))
		if v.Port == 22 {
			d.Command = fmt.Sprintf("ssh -p %d user@%s", v.ListenPort+1, s.at.name)
		}
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'sha256-"+inviteScriptHash+"'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex")
	w.WriteHeader(code)
	inviteTemplate.Execute(w, d)
}

var inviteScriptHash = func() string {
	_, rest, _ := strings.Cut(inviteHTML, "<script>")
	script, _, _ := strings.Cut(rest, "</script>")
	sum := sha256.Sum256([]byte(script))
	return base64.StdEncoding.EncodeToString(sum[:])
}()

// tracked closes what it has accepted. An http.Server forgets connections that
// have become web sockets.
type tracked struct {
	net.Listener
	mu     sync.Mutex
	open   map[net.Conn]bool
	closed bool
}

type trackedConn struct {
	net.Conn
	l *tracked
}

func (l *tracked) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		c.Close()
		return nil, net.ErrClosed
	}
	t := &trackedConn{c, l}
	l.open[t] = true
	return t, nil
}

func (c *trackedConn) Close() error {
	c.l.mu.Lock()
	delete(c.l.open, c)
	c.l.mu.Unlock()
	return c.Conn.Close()
}

func (l *tracked) closeAll() {
	l.mu.Lock()
	l.closed = true
	var all []net.Conn
	for c := range l.open {
		all = append(all, c)
	}
	l.mu.Unlock()
	for _, c := range all {
		c.Close()
	}
}
