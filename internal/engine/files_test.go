package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tailscale.com/net/netns"
	"tailscale.com/tstest/integration"
	"tailscale.com/types/logger"

	"network-mesh/internal/config"
)

const officialPath = "/v0/put/"

func init() { putPath = "/v0/test-put/" }

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		"звіт 2026.pdf": "звіт 2026.pdf", "../../.bashrc": "_.._.bashrc", `C:\x\a?.txt`: "C__x_a_.txt", "con.txt": "_con.txt",
		" .. ": "file", "a\u202egpj.exe": "a_gpj.exe", "a\nb": "a_b", strings.Repeat("я", 300) + ".zip": strings.Repeat("я", 98) + ".zip",
	} {
		if got := safeName(in); got != want {
			t.Errorf("%q: %q, not %q", in, got, want)
		}
	}
}

func TestSave(t *testing.T) {
	dir := t.TempDir()
	for _, want := range []string{"a.txt", "a (1).txt", "a (2).txt"} {
		path, err := save(dir, "a.txt", 1, strings.NewReader("x"))
		if err != nil || filepath.Base(path) != want {
			t.Error(path, err)
		}
	}
	if _, err := save(dir, "b", 5, strings.NewReader("x")); err == nil {
		t.Error("a cut file is fine")
	}
	if l, _ := os.ReadDir(dir); len(l) != 3 {
		t.Errorf("%d files are left", len(l))
	}
}

// fileLab is two computers of one person with this program.
func fileLab(t *testing.T) (a, b *Manager, n *tailnet) {
	netns.SetEnabled(false)
	n = newTailnet(t, integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1"), "files."+labZone)
	n.control.AllNodesSameUser = true
	start := func(name string) *Manager {
		m, err := New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Close)
		into := t.TempDir()
		update(t, m, func(c *config.Config) {
			c.Settings.ProxyPort, c.Settings.FilesDir = freePort(t), into
			c.Profiles = []config.Profile{{ID: "n", Name: "Net", Alias: "net", Hostname: name, ControlURL: n.url, Enabled: true}}
		})
		return m
	}
	a, b = start("one"), start("two")
	waitOn(t, a, 1, "n")
	waitOn(t, b, 1, "n")
	return a, b, n
}

func TestFiles(t *testing.T) {
	a, b, _ := fileLab(t)
	eventually(t, "the other computer takes files", func() error {
		if p := a.State().Profiles[0].Peers; len(p) != 1 || !p[0].Files {
			return fmt.Errorf("%+v", p)
		}
		return nil
	})
	data := bytes.Repeat([]byte("0123456789abcdef"), 1<<17) // 2 MB
	send := func(r io.Reader, size int64) error {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		return a.SendFile(ctx, "n", "two", "../фото 1.jpg", size, r)
	}
	for _, size := range []int64{int64(len(data)), -1} {
		if err := send(bytes.NewReader(data), size); err != nil {
			t.Fatal(err)
		}
		got, sent := b.State().Files[0], a.State().Files[0]
		if saved, err := os.ReadFile(got.Path); err != nil || !bytes.Equal(saved, data) || filepath.Dir(got.Path) != b.FilesDir() {
			t.Errorf("%+v %v", got, err)
		}
		if !got.In || got.Device != "one" || got.State != "done" || got.Done != int64(len(data)) || sent.In || sent.Device != "two" || sent.State != "done" {
			t.Errorf("%+v %+v", got, sent)
		}
	}

	// A file that stops on its way leaves nothing behind.
	r, w := io.Pipe()
	done := make(chan error)
	go func() { done <- send(r, 1<<30) }()
	w.Write(data)
	eventually(t, "a file is on its way", func() error {
		if f := b.State().Files; f[0].State != "going" || f[0].Done == 0 {
			return fmt.Errorf("%+v", f[0])
		}
		return nil
	})
	if err := b.ForgetFile(b.State().Files[0].ID); err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			if _, err := w.Write(data); err != nil {
				return
			}
		}
	}()
	if err := <-done; err == nil {
		t.Error("a stopped file has arrived")
	}
	r.Close()
	eventually(t, "it is an error", func() error {
		if f := b.State().Files[0]; f.State != "error" {
			return errors.New(f.State)
		}
		return nil
	})
	if l, _ := os.ReadDir(b.FilesDir()); len(l) != 2 {
		t.Errorf("%d files", len(l))
	}

	update(t, b, func(c *config.Config) { c.Settings.NoFiles = true })
	var ce *config.Error
	if err := send(bytes.NewReader(data), int64(len(data))); !errors.As(err, &ce) || ce.Code != "file_no" {
		t.Errorf("a refused file: %v", err)
	}
}

// Tailscale's own programs understand what is sent to them.
func TestFilesToTailscale(t *testing.T) {
	a, _, n := fileLab(t)
	phone := n.device(t, "phone")
	waitOn(t, a, 2, "n")
	old := putPath
	putPath = officialPath
	defer func() { putPath = old }()
	eventually(t, "the file is sent", func() error {
		return a.SendFile(t.Context(), "n", "phone", "фото 1.jpg", 5, strings.NewReader("12345"))
	})
	lc, err := phone.LocalClient()
	if err != nil {
		t.Fatal(err)
	}
	list, err := lc.WaitingFiles(t.Context())
	if err != nil || len(list) != 1 || list[0].Name != "фото 1.jpg" || list[0].Size != 5 {
		t.Errorf("%+v %v", list, err)
	}
}

// Devices of other people send nothing without asking.
func TestFilesOfOthers(t *testing.T) {
	l := newLab(t)
	m := newManager(t, l, t.TempDir())
	waitOn(t, m, 2, "w")
	for _, p := range m.State().Profiles[0].Peers {
		if p.Files {
			t.Errorf("%s takes files", p.Name)
		}
	}
	st, _ := m.conn("w").snapshot()
	c := l.workPC.HTTPClient()
	c.Timeout = 10 * time.Second
	req, _ := http.NewRequest("PUT", st.Self.PeerAPIURL[0]+putPath+"x", strings.NewReader("x"))
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden || len(m.State().Files) != 0 {
		t.Errorf("%s %+v", res.Status, m.State().Files)
	}
}

func TestShareFile(t *testing.T) {
	l := newLab(t)
	m := newManager(t, l, t.TempDir())
	waitOn(t, m, 2, "w")
	id, err := m.ShareFile(config.Invite{Name: "звіт.pdf", Via: "w", Once: true, Expires: time.Now().Add(time.Hour)}, 10, strings.NewReader("0123456789"))
	if err != nil {
		t.Fatal(err)
	}
	var link string
	eventually(t, "the link", func() error {
		for _, v := range m.State().Invites {
			if v.ID == id && v.State == "on" && v.URL != "" {
				link = v.URL
				return nil
			}
		}
		return errors.New("not there")
	})
	jar, _ := cookiejar.New(nil)
	c := l.workPC.HTTPClient()
	c.Jar, c.Timeout = jar, 15*time.Second
	do := func(c *http.Client, method, url, ranges string) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest(method, url, nil)
		if ranges != "" {
			req.Header.Set("Range", ranges)
		}
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, string(b)
	}
	if r, b := do(c, "GET", link, ""); r.StatusCode != 200 || !strings.Contains(b, "звіт.pdf") || strings.Contains(b, "0123456789") {
		t.Errorf("%s %s", r.Status, b)
	}
	if r, _ := do(c, "GET", link+"/get", ""); r.StatusCode == 200 {
		t.Error("the file comes without the button")
	}
	if r, b := do(c, "POST", link, ""); b != "0123456789" || !strings.Contains(r.Header.Get("Content-Disposition"), "attachment") {
		t.Errorf("%s %s %v", r.Status, b, r.Header)
	}
	if r, b := do(c, "GET", link+"/get", "bytes=5-"); r.StatusCode != http.StatusPartialContent || b != "56789" {
		t.Errorf("%s %s", r.Status, b)
	}
	other := l.workServer.HTTPClient()
	other.Timeout = 15 * time.Second
	if r, b := do(other, "POST", link, ""); r.StatusCode != http.StatusGone || b == "0123456789" {
		t.Errorf("a second guest: %s %s", r.Status, b)
	}

	// The copy goes with the link, but not at once: a new one could be on its way.
	copies := func() int { l, _ := os.ReadDir(m.outbox()); return len(l) }
	update(t, m, func(c *config.Config) { c.Invites = nil })
	if m.tidyOutbox(); copies() != 1 {
		t.Error("a new copy is gone")
	}
	list, _ := os.ReadDir(m.outbox())
	old := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(m.outbox(), list[0].Name()), old, old)
	if m.tidyOutbox(); copies() != 0 {
		t.Error("the copy stays")
	}
}
