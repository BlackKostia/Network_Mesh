package netsetup

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const theirHosts = "127.0.0.1 localhost\n10.0.0.5 printer.home nas.taken.tsm\n# end" // without a last newline

func namesPlan() Plan {
	return Plan{Addr: "10.213.77.1/24", Routes: []string{"198.18.0.0/16"}, DNS: "10.213.77.254", Domains: []string{"ts.net", "tsm"}, Short: "tsm"}
}

// names starts the service on files of the test.
func names(t *testing.T, plan func() Plan) (ended chan error) {
	t.Helper()
	oldHosts, oldSocket := etcHosts, namesSocket
	dir := t.TempDir()
	etcHosts, namesSocket = filepath.Join(dir, "hosts"), filepath.Join(dir, "s")
	if err := os.WriteFile(etcHosts, []byte(theirHosts), 0o640); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", namesSocket)
	if err != nil {
		t.Fatal(err)
	}
	ended = make(chan error, 1)
	over := make(chan struct{})
	go func() { ended <- serveNames(l, 300*time.Millisecond, plan); close(over) }()
	t.Cleanup(func() {
		// The clients are gone by now, so the service ends by itself. Until then
		// it still uses the file.
		select {
		case <-over:
		case <-time.After(10 * time.Second):
			t.Error("the service does not end")
		}
		etcHosts, namesSocket = oldHosts, oldSocket
	})
	return ended
}

func tunnel(t *testing.T) *Tunnel {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	tun := &Tunnel{File: f}
	t.Cleanup(func() { tun.Close() })
	return tun
}

func hostsNow(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(etcHosts)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestNamesService(t *testing.T) {
	ended := names(t, namesPlan)
	before, _ := os.Stat(etcHosts)
	a, b := tunnel(t), tunnel(t)
	if !OrderNames(a, NamesOrder{Hosts: map[string]string{
		"nas.home.tsm": "198.18.0.1", "nas.taken.tsm": "198.18.0.2",
		"google.com": "198.18.0.3", "bank.tsm": "203.0.113.9", "x.tsm\n1.1.1.1 y": "198.18.0.4",
	}}) {
		t.Fatal("the order was refused")
	}
	const begin, end = "\n# Network_Mesh begin (removed when its mode for all programs is off)\n", "# Network_Mesh end\n"
	if got := hostsNow(t); got != theirHosts+begin+"198.18.0.1 nas.home.tsm\n"+end {
		t.Errorf("%q", got)
	}
	if !OrderNames(b, NamesOrder{Hosts: map[string]string{"pc.home.tsm": "198.18.0.5"}}) {
		t.Fatal("a second copy was refused")
	}
	if got := hostsNow(t); !strings.Contains(got, "198.18.0.1 nas.home.tsm\n198.18.0.5 pc.home.tsm\n") {
		t.Errorf("%q", got)
	}
	// Turned off in one, and the other one crashes.
	if !OrderNames(a, NamesOrder{}) {
		t.Error("nothing was refused")
	}
	for range 50 {
		if !strings.Contains(hostsNow(t), "nas.home.tsm") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := hostsNow(t); strings.Contains(got, "nas.home.tsm") || !strings.Contains(got, "pc.home.tsm") {
		t.Errorf("%q", got)
	}
	b.names.Close()
	select {
	case err := <-ended:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the service does not end")
	}
	if got := hostsNow(t); got != theirHosts {
		t.Errorf("left as %q", got)
	}
	after, _ := os.Stat(etcHosts)
	if !os.SameFile(before, after) || after.Mode() != before.Mode() {
		t.Error("it is another file now")
	}
	if OrderNames(b, NamesOrder{Hosts: map[string]string{"pc.home.tsm": "198.18.0.5"}}) {
		t.Error("works without a service")
	}
}

func TestSetHostsRefuses(t *testing.T) {
	old := etcHosts
	t.Cleanup(func() { etcHosts = old })
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	os.WriteFile(real, []byte(theirHosts), 0o644)
	etcHosts = filepath.Join(dir, "hosts")
	if err := os.Symlink(real, etcHosts); err != nil {
		t.Fatal(err)
	}
	if setHosts(map[string]string{"a.tsm": "198.18.0.1"}) == nil {
		t.Error("followed a link")
	}
	if err := setHosts(nil); err != nil { // nothing to remove is no fault
		t.Error(err)
	}
	if b, _ := os.ReadFile(real); string(b) != theirHosts {
		t.Errorf("%q", b)
	}
	os.Remove(etcHosts)
	if err := setHosts(nil); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(etcHosts); !errors.Is(err, os.ErrNotExist) {
		t.Error("made a file for nothing")
	}
}

func TestNamesUnits(t *testing.T) {
	if _, err := exec.LookPath("systemd-analyze"); err != nil {
		t.Skip("no systemd-analyze")
	}
	dir := t.TempDir()
	args := []string{"verify"}
	for name, text := range namesUnits("/bin/true", 1000) {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(text), 0o644)
		args = append(args, p)
	}
	if out, _ := exec.Command("systemd-analyze", args...).CombinedOutput(); strings.Contains(string(out), namesUnit) {
		t.Errorf("%s", out)
	}
}

func TestNamesLimits(t *testing.T) {
	names(t, namesPlan)
	tun := tunnel(t)
	few := map[string]string{"nas.home.tsm": "198.18.0.1"}
	if !OrderNames(tun, NamesOrder{Hosts: few}) {
		t.Fatal("refused")
	}
	many := map[string]string{}
	for i := range maxNames + 1 {
		many[fmt.Sprintf("d%d.home.tsm", i)] = "198.18.0.1"
	}
	if OrderNames(tun, NamesOrder{Hosts: many}) {
		t.Error("took too many names")
	}
	if got := hostsNow(t); strings.Count(got, "198.18.") != 1 {
		t.Errorf("%d bytes", len(got))
	}
}

// A service that hangs must not hold up whoever turns the mode off.
func TestNamesHang(t *testing.T) {
	old := namesSocket
	t.Cleanup(func() { namesSocket = old })
	namesSocket = filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", namesSocket)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	tun := tunnel(t)
	done := make(chan bool)
	go func() { done <- OrderNames(tun, NamesOrder{Hosts: map[string]string{"a.tsm": "198.18.0.1"}}) }()
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	if !OrderNames(tun, NamesOrder{}) || <-done || time.Since(start) > time.Second {
		t.Errorf("took %v", time.Since(start))
	}
}
