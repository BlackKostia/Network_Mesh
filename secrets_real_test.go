package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"tailscale.com/ipn"

	"network-mesh/internal/engine"
	"network-mesh/internal/vault"
	"network-mesh/internal/vault/tsstate"
)

// realLab drives two real programs with one data directory.
type realLab struct {
	*testing.T
	dir, fresh, old string
	secrets         []string // must not be in any file
}

// start runs "serve" of a program. stop ends it at once, as a power cut does.
func (l *realLab) start(exe string) (r remote, stop func()) {
	l.Helper()
	c := exec.Command(exe, "-dir", l.dir, "serve", "-port", "0")
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if err := c.Start(); err != nil {
		l.Fatal(err)
	}
	stop = func() { c.Process.Kill(); c.Wait() }
	l.Cleanup(stop)
	return l.wait(), stop
}

func (l *realLab) wait() (r remote) {
	l.Helper()
	l.until("the program answers", func() bool {
		var err error
		r, err = findRemote(l.dir)
		return err == nil
	})
	return r
}

func (l *realLab) until(what string, f func() bool) {
	l.Helper()
	for end := time.Now().Add(60 * time.Second); !f(); time.Sleep(300 * time.Millisecond) {
		if time.Now().After(end) {
			b, _ := os.ReadFile(filepath.Join(l.dir, "service.log"))
			l.Fatalf("not in time: %s\n%s", what, b)
		}
	}
	l.Log("ok:", what)
}

func (l *realLab) state(r remote) engine.State {
	l.Helper()
	var s engine.State
	if err := r.call("GET", "state", nil, &s); err != nil {
		l.Fatal(err)
	}
	return s
}

// inPlain lists the files that have a secret as it is.
func (l *realLab) inPlain() (names []string) {
	filepath.WalkDir(l.dir, func(name string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() && e.Name() != "serve.json" {
			b, _ := os.ReadFile(name)
			for _, s := range l.secrets {
				if bytes.Contains(b, []byte(s)) {
					names = append(names, e.Name())
					break
				}
			}
		}
		return nil
	})
	return names
}

func (l *realLab) run(args ...string) {
	l.Helper()
	b, err := exec.Command(l.fresh, append([]string{"-dir", l.dir}, args...)...).CombinedOutput()
	l.Logf("%v: %s", args, b)
	if err != nil {
		l.Fatal(args, err)
	}
}

func (l *realLab) identity(id string) map[string][]byte {
	l.Helper()
	b, err := os.ReadFile(filepath.Join(l.dir, "networks", id, "tailscaled.state"))
	m := map[string][]byte{}
	if err == nil {
		err = json.Unmarshal(b, &m)
	}
	if err != nil {
		l.Fatal(err)
	}
	return m
}

// TestRealSecrets updates a released version with saved secrets to this one, on
// a system whose own store holds the key.
func TestRealSecrets(t *testing.T) {
	l := &realLab{T: t, dir: filepath.Join(t.TempDir(), "data"), fresh: os.Getenv("NM_NEW"), old: os.Getenv("NM_OLD")}
	if l.fresh == "" || l.old == "" {
		t.Skip("needs NM_NEW and NM_OLD, a released version")
	}
	service := os.Getenv("NM_SERVICE") != ""
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" { // the user's folder is not an administrator's
		if b, err := exec.Command("icacls", l.dir, "/setowner", os.Getenv("USERNAME")).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
	}
	// A server that never answers, so the networks only make their keys.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	r, stop := l.start(l.old)
	var made struct{ ID string }
	if err := r.call("POST", "profile/save", map[string]any{"name": "Lab", "alias": "lab", "hostname": "lab", "controlURL": "http://" + ln.Addr().String(), "enabled": true}, &made); err != nil {
		t.Fatal(err)
	}
	id := l.state(r).Profiles[0].ID
	l.until("the old version has saved an identity in plain text", func() bool {
		b, _ := os.ReadFile(filepath.Join(l.dir, "networks", id, "tailscaled.state"))
		return bytes.Contains(b, []byte("_machinekey"))
	})
	time.Sleep(time.Second)
	stop()
	before := l.identity(id)
	for _, v := range before {
		if len(v) > 20 {
			l.secrets = append(l.secrets, base64.StdEncoding.EncodeToString(v))
		}
	}
	for name, text := range map[string]string{
		"routers.json":   `[{"id":"r1","name":"Router","net":"none","mac":"02:00:00:00:00:01","login":{"kind":"asus","host":"192.0.2.1","user":"admin","password":"router-pass-word"},"known":{},"pauses":{},"skips":{},"applied":{}}]`,
		"computers.json": `{"share":"","trusted":[],"computers":[{"id":"c1","name":"PC","net":"` + id + `","node":"n1","token":"computer-to-ken"}]}`,
	} {
		if err := os.WriteFile(filepath.Join(l.dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	l.secrets = append(l.secrets, "router-pass-word", "computer-to-ken")
	if got := l.inPlain(); len(got) != 3 {
		t.Fatalf("plain at the start: %v", got)
	}

	same := func(when string) {
		t.Helper()
		if got := l.inPlain(); len(got) > 0 {
			t.Errorf("%s: in plain text in %v", when, got)
		}
		s, err := tsstate.Open(vault.Open(l.dir, false), filepath.Join(l.dir, "networks", id), id)
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		for k, v := range before {
			// Its settings may change, the keys may not.
			if b, err := s.ReadState(ipn.StateKey(k)); err != nil || strings.HasPrefix(k, "_machinekey") && !bytes.Equal(b, v) {
				t.Errorf("%s: %s is another one: %v", when, k, err)
			}
		}
	}
	good := func(r remote, when string) {
		t.Helper()
		var s engine.State
		l.until(when+": everything is sealed", func() bool {
			s = l.state(r)
			return s.Secrets.Kind == "" && s.Secrets.By != "" && s.Secrets.Open == 0 && s.Secrets.Unsaved == 0
		})
		t.Logf("%+v", s.Secrets)
		if len(s.Routers) != 1 || len(s.Computers.Computers) != 1 || len(s.Profiles) != 1 {
			t.Errorf("%s: something is missing: %d routers, %d computers, %d networks", when, len(s.Routers), len(s.Computers.Computers), len(s.Profiles))
		}
		if strings.HasPrefix(s.Profiles[0].Error, "secret_") {
			t.Errorf("%s: %s", when, s.Profiles[0].Error)
		}
	}

	if service && runtime.GOOS == "linux" { // no keyring there, so all stays as it is until the user decides
		r, stop = l.start(l.fresh)
		// "locked" if a keyring is installed, which nobody has opened here.
		if s := l.state(r); s.Secrets.Kind != "none" && s.Secrets.Kind != "locked" || s.Secrets.Open != 3 || !s.Secrets.CanBoot || len(s.Routers) != 1 {
			t.Errorf("without a keyring: %+v", s.Secrets)
		}
		stop()
		if got := l.inPlain(); len(got) != 3 {
			t.Errorf("without a keyring: plain files %v", got)
		}
		l.run("protect")
	}
	// Without the service, the user's own store has the key.
	r, stop = l.start(l.fresh)
	good(r, "after the update")
	stop()
	same("after the update")

	if next := os.Getenv("NM_NEXT"); next != "" {
		r, stop = l.start(next)
		good(r, "with another build")
		stop()
	}

	// Somebody starts the old version again. It must not damage anything.
	sealed, _ := os.ReadFile(filepath.Join(l.dir, "routers.sealed.json"))
	r, stop = l.start(l.old)
	if s := l.state(r); len(s.Profiles) != 1 || len(s.Routers) != 0 {
		t.Errorf("the old version sees %d networks, %d routers", len(s.Profiles), len(s.Routers))
	}
	time.Sleep(3 * time.Second)
	stop()
	if b, _ := os.ReadFile(filepath.Join(l.dir, "routers.sealed.json")); len(b) == 0 || !bytes.Equal(b, sealed) {
		t.Error("the old version has changed the sealed file")
	}
	r, stop = l.start(l.fresh)
	good(r, "after the old version")
	stop()
	if got := l.inPlain(); len(got) > 0 {
		t.Errorf("after the old version: in plain text in %v", got)
	}
	if _, err := os.Stat(filepath.Join(l.dir, "networks", id, "tailscaled.state")); err == nil {
		t.Error("the plain identity of the old version is still there")
	}

	if !service {
		return
	}
	before = map[string][]byte{} // the old version has made another identity
	if runtime.GOOS == "darwin" {
		l.run("protect") // the installation runs as root there
		if b, err := exec.Command("sudo", l.fresh, "-dir", l.dir, "service", "install").CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
		defer exec.Command("sudo", l.fresh, "-dir", l.dir, "service", "remove").Run()
	} else {
		l.run("service", "install")
		defer exec.Command(l.fresh, "-dir", l.dir, "service", "remove").Run()
	}
	r = l.wait()
	good(r, "in the service")
	if s := l.state(r).Secrets; !s.Service || !s.Boot {
		t.Errorf("the service can't open the key before sign-in: %+v", s)
	}
	same("with the service")
	if runtime.GOOS == "darwin" {
		if b, err := exec.Command("sudo", l.fresh, "-dir", l.dir, "service", "remove").CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
	} else {
		l.run("service", "remove")
	}
	r, stop = l.start(l.fresh)
	good(r, "without the service again")
	stop()
	same("without the service again")

	// A copy of the folder without the store of this computer opens nothing.
	os.WriteFile(filepath.Join(l.dir, "vault.json"), []byte(`{"id":"0000000000000000","check":"x"}`), 0o600)
	want := "lost"
	if runtime.GOOS == "linux" { // no keyring runs here, and it may have the key
		want = "locked"
	}
	// The window offers a new key in both cases.
	if s := vault.Open(l.dir, false).State(); s.Kind != want || !s.Used {
		t.Errorf("a foreign folder: %+v", s)
	}
}
