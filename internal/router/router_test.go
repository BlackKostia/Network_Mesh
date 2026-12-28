package router

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fakes() map[string]http.Handler {
	netgear := &fakeNetgear{}
	netgear.on = true
	return map[string]http.Handler{
		"tplink/plain": newTPLink("plain"), "tplink/classic": newTPLink("classic"), "tplink/sg": newTPLink("sg"), "tplink/ax72": newTPLink("ax72"),
		"tplink/c80": newC80(), "tpcgi/plain": newTPCGI("plain"), "tpcgi/gdpr": newTPCGI("gdpr"), "tpcgi/raw": newTPCGI("raw"), "xiaomi/new": &fakeXiaomi{}, "xiaomi/old": &fakeXiaomi{old: true}, "asus/": newASUS(), "keenetic/": &fakeKeenetic{},
		"mikrotik/": newMikroTik(), "netgear/": netgear, "fritzbox/": &fakeFritz{},
		"tprpm/md5": newTPRpm("md5"), "tprpm/cookie": newTPRpm("cookie"), "tprpm/basic": newTPRpm("basic"), "linksys/": &fakeLinksys{}, "unifi/": &fakeUniFi{},
	}
}

// Every router goes through the same steps.
func TestRouters(t *testing.T) {
	for name, h := range fakes() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, host := serveBoth(t, h)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			kind, variant, _ := strings.Cut(name, "/")
			if got := Detect(ctx, host); got != kind {
				t.Errorf("detected %q", got)
			}
			if _, err := Open(ctx, &Login{Kind: kind, Host: host, User: fakeUser, Password: "wrong"}); err != ErrPassword {
				t.Errorf("wrong password: %v", err)
			}
			l := &Login{Kind: kind, Host: host, User: fakeUser, Password: fakePass}
			r, err := Open(ctx, l)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { r.Close() }()
			if variant != "" && kind != "xiaomi" {
				if l.Variant != variant {
					t.Errorf("variant %q", l.Variant)
				}
				r.Close()
				if r, err = Open(ctx, l); err != nil { // as saved
					t.Fatal(err)
				}
			}
			if r.Model() == "" {
				t.Error("no model")
			}
			state := func(what string, blocked ...string) Client {
				t.Helper()
				list, err := r.Clients(ctx)
				if err != nil {
					t.Fatalf("%s: %v", what, err)
				}
				for _, mac := range []string{phone, tablet} {
					c, ok := find(list, mac)
					if !ok || c.Blocked != slices.Contains(blocked, mac) {
						t.Fatalf("%s: %v %+v", what, blocked, list)
					}
				}
				c, _ := find(list, phone)
				return c
			}
			c := state("start")
			if c.Name == "" || c.IP == "" || !c.Online {
				t.Errorf("%+v", c)
			}
			ok := func(undo string, err error) string {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
				return undo
			}
			undo := ok(r.Block(ctx, c, time.Time{}))
			state("phone", phone)
			ok(r.Block(ctx, c, time.Now().Add(time.Hour)))
			state("phone again", phone)
			undo2 := ok(r.Block(ctx, Client{MAC: tablet, Name: "Планшет <1>"}, time.Now().Add(time.Hour)))
			state("both", phone, tablet)
			ok("", r.Unblock(ctx, c, undo))
			state("tablet", tablet)
			ok("", r.Unblock(ctx, c, undo))
			ok("", r.Unblock(ctx, Client{MAC: tablet}, undo2))
			state("end")
		})
	}
}

func openFake(t *testing.T, kind string, h http.Handler) Router {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	r, err := Open(t.Context(), &Login{Kind: kind, Host: strings.TrimPrefix(s.URL, "http://"), User: fakeUser, Password: fakePass})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// A list that the user made and turned off must not come to life, and a list
// of allowed devices must stay as it is.
func TestForeignRules(t *testing.T) {
	for name, set := range map[string]func(*fake){
		"off":   func(f *fake) { f.blocked = []string{tablet} },
		"white": func(f *fake) { f.on, f.white = true, true },
	} {
		tp, c80 := newTPLink("classic"), newC80()
		set(&tp.fake)
		set(&c80.fake)
		for _, h := range []http.Handler{tp, c80} {
			if _, err := openFake(t, "tplink", h).Block(t.Context(), Client{MAC: phone}, time.Time{}); err != ErrRules {
				t.Errorf("%s %T: %v", name, h, err)
			}
		}
	}
	a := newASUS()
	a.nv["MULTIFILTER_MAC"], a.nv["MULTIFILTER_DEVICENAME"], a.nv["MULTIFILTER_ENABLE"] = strings.ToUpper(tablet), "Tablet", "1"
	a.nv["MULTIFILTER_MACFILTER_DAYTIME_V2"] = "W03E21000700"
	r := openFake(t, "asus", a)
	if _, err := r.Block(t.Context(), Client{MAC: phone}, time.Time{}); err != ErrRules {
		t.Errorf("asus: %v", err)
	}
	if _, err := openFake(t, "netgear", &fakeNetgear{}).Block(t.Context(), Client{MAC: phone}, time.Time{}); err == nil {
		t.Error("netgear with its control off")
	}
}

func TestTPRpmRules(t *testing.T) {
	f := newTPRpm("md5")
	for i := range 9 { // more than a page
		n := strconv.Itoa(i)
		f.hosts = append(f.hosts, []string{"1", "pc" + n, "192.168.0." + n, "192.168.0." + n, ""})
		f.rules = append(f.rules, []string{"homework" + n, n, "255", "0", "pc" + n, "NA", "evening", "1"})
	}
	r := openFake(t, "tprpm", f)
	if _, err := r.Block(t.Context(), Client{MAC: phone}, time.Time{}); err != ErrRules { // it would wake the rules
		t.Error(err)
	}
	f.on, f.only = true, true
	if _, err := r.Block(t.Context(), Client{MAC: phone}, time.Time{}); err != ErrRules { // allowed devices only
		t.Error(err)
	}
	f.only = false
	for _, m := range []string{phone, tablet} {
		if _, err := r.Block(t.Context(), Client{MAC: m}, time.Time{}); err != nil {
			t.Error(err)
		}
	}
	for _, m := range []string{phone, tablet} {
		if err := r.Unblock(t.Context(), Client{MAC: m}, ""); err != nil {
			t.Error(err)
		}
	}
	if !f.on || len(f.rules) != 9 || len(f.hosts) != 9 || f.rules[8][1] != "8" {
		t.Error(f.on, f.rules, f.hosts)
	}
	if r.Close(); f.session != "" {
		t.Error("still signed in")
	}
}

func TestTPRpmCounts(t *testing.T) {
	for _, n := range []string{"2305843009213693952", "2", "-1", "x"} {
		h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, "var hosts_lists_data_param = new Array(1,2,3,4,5,6,7,8 );var hosts_lists_page_param = new Array(1,0,"+n+",8,1 );"+
				"var DHCPDynList = new Array(1,2,3,4,5,6,7,8 );var DHCPDynPara = new Array("+n+",8 );")
		})
		_, host := serveBoth(t, h)
		r := &tpRpm{w: newWeb(host), variant: "basic"}
		if rows, _, err := r.lists(t.Context(), "x", "hosts_lists", 5); n != "x" && err == nil || len(rows) > 0 {
			t.Errorf("%s: %v %v", n, rows, err)
		}
		if list, err := r.Clients(t.Context()); err == nil {
			t.Errorf("%s: %v", n, list)
		}
		r.Close()
	}
}

func TestJSArray(t *testing.T) {
	for in, want := range map[string]string{
		"var a = new Array(\n1, \"x, \\\"y)\", 0,0 );": `1|x, "y)|0|0`, "var a = new Array(0,0 );": "0|0",
		"var a = new Array(": "-", `var a = new Array("x`: "-", "var a = new Array(1": "-", "var b = new Array(1 );": "-", `var a = new Array("x\\`: "-",
	} {
		got, ok := jsArray(in, "a")
		if s := strings.Join(got, "|"); ok != (want != "-") || ok && s != want {
			t.Errorf("%s: %q %v", in, s, ok)
		}
	}
}

// The rule that a device had comes back after the pause.
func TestLinksysOwnRule(t *testing.T) {
	own := `{"isEnabled":true,"description":"school","macAddresses":["` + strings.ToUpper(phone) + `"],"wanSchedule":{"monday":"` + strings.Repeat("1", 48) + `"},"blockedURLs":["a.example"],"extra":7}`
	f := &fakeLinksys{rules: []json.RawMessage{json.RawMessage(own)}}
	f.on = true
	r, c := openFake(t, "linksys", f), Client{MAC: phone}
	undo, err := r.Block(t.Context(), c, time.Time{})
	if err != nil || !strings.Contains(string(f.rules[0]), "a.example") {
		t.Fatal(err, f.rules)
	}
	if err := r.Unblock(t.Context(), c, undo); err != nil || len(f.rules) != 1 || string(f.rules[0]) != own {
		t.Fatal(err, f.rules)
	}
	f.on = false // then the last of two pauses turns it off again
	other := Client{MAC: tablet}
	undo, err = r.Block(t.Context(), c, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Block(t.Context(), other, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := r.Unblock(t.Context(), c, undo); err != nil || !f.on {
		t.Fatal(err, f.on)
	}
	if err := r.Unblock(t.Context(), other, ""); err != nil || f.on || len(f.rules) != 1 || string(f.rules[0]) != own {
		t.Fatal(err, f.on, f.rules)
	}
	if _, err := r.Block(t.Context(), Client{MAC: tablet}, time.Time{}); err != ErrRules { // it would wake the rule
		t.Error(err)
	}
}

func TestUniFiSignIn(t *testing.T) {
	f := &fakeUniFi{code: true}
	l, host := serveBoth(t, f)
	login := &Login{Kind: "unifi", Host: host, User: fakeUser, Password: fakePass}
	var e *Error
	if _, err := Open(t.Context(), login); !errors.As(err, &e) || e.Code != "rt_two_factor" {
		t.Error(err)
	}
	f.code = false
	r, err := Open(t.Context(), login)
	if err != nil {
		t.Fatal(err)
	}
	if r.Close(); f.in {
		t.Error("still signed in")
	}
	l.only.Store(true) // a new address must not get the password without HTTPS either
	if _, err := Open(t.Context(), &Login{Kind: "unifi", Host: host, User: fakeUser, Password: fakePass}); err == nil || f.in {
		t.Error(err)
	}
}

func TestTPCGIRules(t *testing.T) {
	own := map[string]string{"ruleName": "homework", "enable": "1", "action": "1", "internalHostRef": "pc"}
	f := newTPCGI("gdpr")
	f.rules = append(f.rules, tpItem{"9,0,0,0,0,0", own})
	r := openFake(t, "tpcgi", f)
	if _, err := r.Block(t.Context(), Client{MAC: phone}, time.Time{}); err != ErrRules { // it would wake the rule
		t.Error(err)
	}
	f.enable, f.deny = "1", "1"
	if _, err := r.Block(t.Context(), Client{MAC: phone}, time.Time{}); err != ErrRules { // allowed devices only
		t.Error(err)
	}
	f.deny = "0"
	if _, err := r.Block(t.Context(), Client{MAC: phone}, time.Time{}); err != nil {
		t.Error(err)
	}
	if err := r.Unblock(t.Context(), Client{MAC: phone}, ""); err != nil || f.enable != "1" || len(f.rules) != 2 || len(f.hosts) != 1 {
		t.Error(err, f.enable, f.rules, f.hosts)
	}
}

// Newer TP-Links send to HTTPS and take another form there.
func TestHTTPSOnly(t *testing.T) {
	s := httptest.NewTLSServer(newTPLink("form"))
	defer s.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, s.URL+r.URL.RequestURI(), http.StatusTemporaryRedirect)
	}))
	defer first.Close()
	l := &Login{Kind: "tplink", Host: strings.TrimPrefix(first.URL, "http://"), User: fakeUser, Password: fakePass}
	for range 2 { // the second time as saved
		r, err := Open(t.Context(), l)
		if err != nil || l.Variant != "form" {
			t.Fatal(err, l.Variant)
		}
		if _, err := r.Block(t.Context(), Client{MAC: phone}, time.Time{}); err != nil {
			t.Fatal(err)
		}
		if list, err := r.Clients(t.Context()); err != nil || !list[0].Blocked {
			t.Fatal(err, list)
		}
		r.Close()
	}
}

// both answers over HTTP and HTTPS at one port, as a router does at two.
type both struct {
	net.Listener
	plain atomic.Bool // the last connection was not encrypted
	only  atomic.Bool // HTTPS is broken
	tls   *tls.Config
}

type peeked struct {
	net.Conn
	r io.Reader
}

func (c peeked) Read(b []byte) (int, error) { return c.r.Read(b) }

func (l *both) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		var b [1]byte
		if _, err := io.ReadFull(c, b[:]); err != nil { // somebody only looks if the port is open
			c.Close()
			continue
		}
		p := peeked{c, io.MultiReader(bytes.NewReader(b[:]), c)}
		if b[0] != 0x16 {
			l.plain.Store(true)
			return p, nil
		}
		if l.only.Load() {
			c.Close()
			continue
		}
		return tls.Server(p, l.tls), nil
	}
}

func testCert(t *testing.T) tls.Certificate {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	x := &x509.Certificate{SerialNumber: big.NewInt(1)}
	b, err := x509.CreateCertificate(rand.Reader, x, x, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{b}, PrivateKey: key}
}

// serveBoth runs a router over HTTP and, if it is one that needs that, HTTPS.
func serveBoth(t *testing.T, h http.Handler) (*both, string) {
	base, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &both{Listener: base, tls: &tls.Config{Certificates: []tls.Certificate{testCert(t)}}}
	_, unifi := h.(*fakeUniFi)
	l.only.Store(!unifi)
	s := &http.Server{Handler: h, ErrorLog: log.New(io.Discard, "", 0)}
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })
	return l, base.Addr().String()
}

// A password that the protocol does not hide goes over HTTPS if the router has
// it, and from then on never without, nor to another key.
func TestNoWayBackToHTTP(t *testing.T) {
	for kind, h := range map[string]http.Handler{"mikrotik": newMikroTik(), "asus": newASUS(), "netgear": &fakeNetgear{}, "linksys": &fakeLinksys{}, "unifi": &fakeUniFi{},
		"tpcgi": newTPCGI("plain"), "tprpm": newTPRpm("cookie")} {
		t.Run(kind, func(t *testing.T) {
			base, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			l := &both{Listener: base, tls: &tls.Config{Certificates: []tls.Certificate{testCert(t)}}}
			s := &http.Server{Handler: h, ErrorLog: log.New(io.Discard, "", 0)}
			go s.Serve(l)
			defer s.Close()
			login := &Login{Kind: kind, Host: base.Addr().String(), User: fakeUser, Password: fakePass}
			open := func() error {
				r, err := Open(t.Context(), login)
				if err == nil {
					r.Close()
				}
				return err
			}
			for range 2 {
				if err := open(); err != nil || l.plain.Load() || login.Base != "https://"+login.Host || login.HostKey == "" {
					t.Fatal(err, l.plain.Load(), login.Base, login.HostKey)
				}
			}
			l.only.Store(true)
			var e *Error
			if err := open(); !errors.As(err, &e) || e.Code != "rt_secure" || l.plain.Load() {
				t.Error("HTTPS fails:", err, l.plain.Load())
			}
			l.only.Store(false)
			old := login.HostKey
			login.HostKey = "SHA256:other"
			if err := open(); err != errHostKey || l.plain.Load() {
				t.Error("another key:", err)
			}
			login.HostKey = old
			if err := open(); err != nil {
				t.Error(err)
			}
		})
	}
}

// Errors reach the log, and addresses hold the key of the session.
func TestErrorsWithoutAddress(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		c, _, _ := w.(http.Hijacker).Hijack()
		io.WriteString(c, "no HTTP\r\n\r\n")
		c.Close()
	}))
	defer s.Close()
	w := newWeb(strings.TrimPrefix(s.URL, "http://"))
	defer w.close()
	for _, url := range []string{"/;stok=secret/admin", "/%zz;stok=secret"} {
		if _, err := w.do(t.Context(), "GET", url, nil); err == nil || strings.Contains(err.Error(), "secret") {
			t.Error(err)
		}
	}
}

// The user's own timetable for a device comes back after the pause.
func TestASUSOwnRule(t *testing.T) {
	a := newASUS()
	a.nv["MULTIFILTER_ALL"], a.nv["MULTIFILTER_MAC"], a.nv["MULTIFILTER_DEVICENAME"] = "1", strings.ToUpper(phone), "Phone"
	a.nv["MULTIFILTER_ENABLE"], a.nv["MULTIFILTER_MACFILTER_DAYTIME_V2"] = "1", "W03E20000600<W04121000900"
	r, c := openFake(t, "asus", a), Client{MAC: phone}
	undo, err := r.Block(t.Context(), c, time.Time{})
	if err != nil || undo != "1" || a.nv["MULTIFILTER_ENABLE"] != "2" {
		t.Fatal(undo, err, a.nv)
	}
	if err := r.Unblock(t.Context(), c, undo); err != nil || a.nv["MULTIFILTER_ENABLE"] != "1" || a.nv["MULTIFILTER_MACFILTER_DAYTIME_V2"] != "W03E20000600<W04121000900" || a.nv["MULTIFILTER_ALL"] != "1" {
		t.Fatal(err, a.nv)
	}
}

func TestMikroTikRules(t *testing.T) {
	m := newMikroTik()
	r := openFake(t, "mikrotik", m)
	c := Client{MAC: phone, IP: "192.168.88.5"}
	if _, err := r.Block(t.Context(), c, time.Now().Add(time.Hour+time.Second)); err != nil {
		t.Fatal(err)
	}
	f := m.table["ip/firewall/filter"]
	if len(f) != 3 || f[1]["src-mac-address"] != strings.ToUpper(phone) || f[1]["action"] != "drop" {
		t.Errorf("not before the rule that accepts: %v", f)
	}
	if left := m.table["ipv6/firewall/connection"]; len(left) != 1 || left[0][".id"] != "*c" {
		t.Fatalf("open IPv6 connections: %v", left)
	}
	if len(m.table["ipv6/firewall/filter"]) != 1 {
		t.Error("nothing for IPv6")
	}
	if x := m.table["ip/firewall/connection"]; len(x) != 1 || x[0][".id"] != "*b" {
		t.Errorf("connections: %v", x)
	}
	task := m.table["system/scheduler"]
	if len(task) != 1 || task[0]["start-date"] != "2026-12-27" || !strings.HasPrefix(task[0]["start-time"], "00:59:3") {
		t.Errorf("task: %v", task)
	}
	if _, err := r.Block(t.Context(), c, time.Time{}); err != nil || len(m.table["system/scheduler"]) != 0 || len(m.table["ip/firewall/filter"]) != 3 {
		t.Errorf("until enabled: %v %v", err, m.table)
	}
}

// One wrong password must not become many: routers lock the user out.
func TestFewTries(t *testing.T) {
	for name, h := range map[string]interface {
		http.Handler
		tries() int
	}{"tplink": newTPLink("sg"), "tpcgi": newTPCGI("gdpr"), "xiaomi": &fakeXiaomi{}, "asus": newASUS(), "keenetic": &fakeKeenetic{}, "netgear": &fakeNetgear{}, "fritzbox": &fakeFritz{},
		"tprpm": newTPRpm("md5"), "linksys": &fakeLinksys{}, "unifi": &fakeUniFi{}} {
		_, host := serveBoth(t, h)
		Open(t.Context(), &Login{Kind: name, Host: host, User: fakeUser, Password: "wrong"})
		if n := h.tries(); n != 1 {
			t.Errorf("%s: %d tries", name, n)
		}
	}
}

func (f *fake) tries() int { f.Lock(); defer f.Unlock(); return f.wrong }

// TestServe keeps the routers running, so that the open libraries, which are
// known to work with real ones, can be tried on them. This checks the fakes.
func TestServe(t *testing.T) {
	if os.Getenv("ROUTER_SERVE") == "" {
		t.Skip("ROUTER_SERVE is not set")
	}
	for name, h := range fakes() {
		s := httptest.NewServer(h)
		defer s.Close()
		fmt.Println("FAKE", name, s.URL)
	}
	fmt.Println("READY")
	time.Sleep(50 * time.Second)
}
