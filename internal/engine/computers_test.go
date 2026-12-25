package engine

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"network-mesh/internal/config"
)

func TestComputers(t *testing.T) {
	l := newLab(t)
	dir := t.TempDir()
	far := newManager(t, l, dir) // the one to control
	near, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(near.Close)
	update(t, near, func(c *config.Config) {
		c.Settings.ProxyPort = freePort(t)
		c.Profiles = []config.Profile{{ID: "x", Name: "Work", Alias: "work", Hostname: "near", ControlURL: l.work.url, Enabled: true}}
	})
	waitOn(t, near, 3, "x")
	waitOn(t, far, 3, "w")
	far.SetRemote(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		io.WriteString(w, r.Method+" "+r.URL.Path+" "+string(b))
	}))
	code := func(want string, err error) {
		t.Helper()
		var ce *config.Error
		if !errors.As(err, &ce) || ce.Code != want {
			t.Errorf("got %v, want %s", err, want)
		}
	}
	if list := near.FindComputers(t.Context()); len(list) != 0 {
		t.Errorf("found without permission: %+v", list)
	}
	_, _, err = far.ShareCode()
	code("not_shared", err)
	if err := far.Share("w"); err != nil {
		t.Fatal(err)
	}
	var found Found
	eventually(t, "the computer is found", func() error {
		list := near.FindComputers(t.Context())
		if len(list) != 1 || list[0].Known {
			return errors.New("not found")
		}
		found = list[0]
		return nil
	})
	pair := func(code string) error {
		_, err := near.PairComputer(t.Context(), found.Net, found.Node, code)
		return err
	}
	code("no_code", pair("12345678"))
	secret, _, _ := far.ShareCode()
	wrong := "00000000"
	if secret == wrong {
		wrong = "00000001"
	}
	for range codeTries {
		code("bad_code", pair(wrong))
	}
	code("no_code", pair(secret)) // guessing uses a code up
	secret, _, _ = far.ShareCode()
	if err := pair(secret[:4] + " " + secret[4:]); err != nil {
		t.Fatal(err)
	}
	code("no_code", pair(secret))
	s := near.State().Computers
	if len(s.Computers) != 1 || !s.Computers[0].Online {
		t.Fatalf("%+v", s)
	}
	id := s.Computers[0].ID
	ask := func() (int, string) {
		w := httptest.NewRecorder()
		near.OnComputer(w, httptest.NewRequest("POST", "/api/on/x/bridge/save", strings.NewReader("{1}")), id, "bridge/save")
		return w.Code, w.Body.String()
	}
	if c, body := ask(); c != 200 || body != "POST /api/bridge/save {1}" {
		t.Errorf("%d %s", c, body)
	}

	// The token works only on the device that got it.
	thief := l.work.device(t, "thief")
	h := &http.Client{Transport: &http.Transport{DialContext: thief.Dial}}
	st, _ := near.conn("x").running()
	ip := nodeByID(st, found.Node).TailscaleIPs[0]
	saved, _ := near.computer(id)
	req, _ := http.NewRequest("GET", "http://"+ip.String()+":41230/api/state", nil)
	req.Header.Set("Authorization", "Bearer "+saved.Token)
	eventually(t, "the thief is refused", func() error {
		res, err := h.Do(req)
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Errorf("a stolen token: %s", res.Status)
		}
		return nil
	})
	// Secrets are in a file of their own, and it stores no token of others.
	b, _ := os.ReadFile(filepath.Join(dir, "computers.json"))
	if strings.Contains(string(b), saved.Token) || !strings.Contains(string(b), hashOf(saved.Token)) {
		t.Errorf("computers.json: %s", b)
	}

	if err := far.Distrust(far.State().Computers.Trusted[0].ID); err != nil {
		t.Fatal(err)
	}
	if c, body := ask(); c != 401 || !strings.Contains(body, "not_trusted") {
		t.Errorf("after the end of trust: %d %s", c, body)
	}
	secret, _, _ = far.ShareCode()
	if err := pair(secret); err != nil {
		t.Fatal(err)
	}
	id = near.State().Computers.Computers[0].ID
	if err := near.RemoveComputer(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if n := len(far.State().Computers.Trusted) + len(near.State().Computers.Computers); n != 0 {
		t.Errorf("%d left after the removal", n)
	}
	if err := far.Share(""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the port closes", func() error {
		ctx, cancel := context.WithTimeout(t.Context(), 4e9)
		defer cancel()
		if len(near.FindComputers(ctx)) > 0 {
			return errors.New("still there")
		}
		return nil
	})
}
