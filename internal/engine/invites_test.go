package engine

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"network-mesh/internal/config"
)

func TestInvites(t *testing.T) {
	l := newLab(t)
	m := newManager(t, l, t.TempDir())
	waitOn(t, m, 2, "w", "h")
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "app", Value: "1", Secure: true, Domain: "example.com", Path: "/"})
			http.Redirect(w, r, "https://"+r.Host+"/home?x=1", http.StatusFound)
		case "/ws":
			c, _, _ := http.NewResponseController(w).Hijack()
			io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
			io.Copy(c, c)
			c.Close()
		default:
			fmt.Fprintf(w, "%s|%s|%s|%s", r.Host, r.URL, r.Header.Get("Cookie"), r.Header.Get("Origin"))
		}
	}))
	defer site.Close()
	port := uint16(site.Listener.Addr().(*net.TCPAddr).Port)
	guest := l.work.device(t, "guest")
	other := l.work.device(t, "other")
	client := func(dial func(ctx context.Context, network, addr string) (net.Conn, error)) *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{Jar: jar, Timeout: 15 * time.Second, Transport: &http.Transport{DialContext: dial, DisableKeepAlives: true}}
	}
	invite := func(v config.Invite) InviteState {
		t.Helper()
		if v.Expires.IsZero() {
			v.Expires = time.Now().Add(time.Hour)
		}
		id, err := m.Invite(v)
		if err != nil {
			t.Fatal(err)
		}
		var out InviteState
		eventually(t, "invitation", func() error {
			for _, s := range m.State().Invites {
				if s.ID == id {
					out = s
				}
			}
			if out.State != "on" || out.URL == "" {
				return fmt.Errorf("%+v", out)
			}
			return nil
		})
		return out
	}
	fetch := func(c *http.Client, url string) (int, string) {
		t.Helper()
		res, err := c.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}

	web := invite(config.Invite{Name: "NAS <b>", Kind: "web", Net: "if:*", Host: "127.0.0.1", Port: port, TLS: true, Path: "login", Via: "w"})
	base, _, _ := strings.Cut(web.URL, "/i/")
	g := client(guest.Dial)
	if code, body := fetch(g, base+"/home"); code != 403 || strings.Contains(body, "NAS") {
		t.Errorf("without the link: %d %s", code, body)
	}
	if code, _ := fetch(g, base+"/i/"+strings.Repeat("A", 26)); code != 404 {
		t.Errorf("a wrong link: %d", code)
	}
	target := fmt.Sprintf("127.0.0.1:%d", port)
	if code, body := fetch(g, web.URL); code != 200 || body != target+"|/home?x=1|app=1|" {
		t.Errorf("the site: %d %s", code, body)
	}
	req, _ := http.NewRequest("POST", base+"/api", nil)
	req.Header.Set("Origin", base)
	if res, err := g.Do(req); err != nil {
		t.Error(err)
	} else if b, _ := io.ReadAll(res.Body); !strings.HasSuffix(string(b), "|https://"+target) {
		t.Errorf("origin: %s", b)
	}
	// An open connection ends together with the invitation.
	c, err := guest.Dial(t.Context(), "tcp", strings.TrimPrefix(base, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(c, "GET /ws HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nCookie: nm_%s=%s\r\n\r\n", web.ID, pass(web.Invite))
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	br := bufio.NewReader(c)
	for line := ""; line != "hello\n"; {
		if line, err = br.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			io.WriteString(c, "hello\n")
		}
	}
	update(t, m, func(c *config.Config) { c.Invites = nil })
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := br.ReadByte(); err == nil || strings.Contains(err.Error(), "timeout") {
		t.Errorf("a web socket after the end: %v", err)
	}

	// Another service opens to the address of the guest who pressed the button.
	tcp := invite(config.Invite{Name: "db", Kind: "tcp", Net: "h", Host: "nas", Port: 80, Via: "w", Once: true})
	dial := func() (string, error) { return ask(guest.Dial(t.Context(), "tcp", tcp.Service)) }
	if out, err := dial(); err == nil {
		t.Errorf("before the link: %q", out)
	}
	g = client(guest.Dial)
	if code, body := fetch(g, tcp.URL); code != 200 || !strings.Contains(body, "<form") || strings.Contains(body, tcp.Service) {
		t.Errorf("the page: %d %s", code, body)
	}
	if out, err := dial(); err == nil {
		t.Errorf("before the button: %q", out)
	}
	// A guest who has just joined the network is not in the list yet.
	conn := m.conns["w"]
	conn.mu.Lock()
	early := *conn.status
	early.Peer = nil
	conn.status = &early
	conn.mu.Unlock()
	res, err := g.Post(tcp.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(res.Body); !strings.Contains(string(b), tcp.Service) {
		t.Errorf("after the button: %s", b)
	}
	if v := m.Config().Invites; len(v) != 1 || len(v[0].Guests) != 1 || !strings.HasPrefix(v[0].Guests[0], config.AllowNode) {
		t.Errorf("the guest is not known as a device: %+v", v)
	}
	expect(t, "the service", "home-nas hi", dial)
	if res, err := client(other.Dial).Post(tcp.URL, "", nil); err != nil || res.StatusCode != http.StatusGone {
		t.Errorf("a second guest: %v %v", res, err)
	}
	if out, err := ask(other.Dial(t.Context(), "tcp", tcp.Service)); err == nil {
		t.Errorf("a stranger: %q", out)
	}
	if qr, err := m.InviteQR(tcp.ID); err != nil || len(qr) < 500 {
		t.Errorf("QR code: %d %v", len(qr), err)
	}
	// It ends by itself.
	tcp.Expires = time.Now().Add(3 * time.Second)
	if _, err := m.Invite(tcp.Invite); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3200 * time.Millisecond)
	if out, err := dial(); err == nil {
		t.Errorf("after the end: %q", out)
	}
	if s := m.State().Invites[0]; s.State != "expired" {
		t.Errorf("%+v", s)
	}
	for _, v := range []config.Invite{
		{Kind: "tcp", Net: "h", Host: "nas", Port: 80, Via: "public:w"}, {Kind: "web", Net: "h", Host: "nas", Port: 80, Via: "if:*"},
		{Kind: "web", Net: "zz", Host: "nas", Port: 80, Via: "w"}, {Kind: "web", Net: "h", Host: "nas", Port: 80, Via: "w", Expires: time.Now().Add(9999 * time.Hour)},
	} {
		if v.Expires.IsZero() {
			v.Expires = time.Now().Add(time.Hour)
		}
		if _, err := m.Invite(v); err == nil {
			t.Errorf("accepted: %+v", v)
		}
	}
}

// The address of a guest means somebody else in another Wi-Fi.
func TestGuestAfterMove(t *testing.T) {
	m, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	at := func(own string) *inviteServer {
		return &inviteServer{m: m, id: "i", at: place{ip: netip.MustParseAddr(own)}}
	}
	guest := netip.MustParseAddr("192.168.1.23")
	home := at("192.168.1.5")
	update(t, m, func(c *config.Config) {
		c.Settings.ProxyEnabled = false
		c.Invites = []config.Invite{{ID: "i", Token: strings.Repeat("t", 26), Kind: config.InviteTCP, Net: "if:*", Host: "localhost", Port: 22,
			Via: "if:wlan0", ListenPort: 20000, Expires: time.Now().Add(time.Hour), Guests: []string{home.guest(guest)}}}
	})
	if !home.admitted(guest) {
		t.Error("the guest is not let in")
	}
	if at("192.168.1.80").admitted(guest) {
		t.Error("a stranger is let in")
	}
}
