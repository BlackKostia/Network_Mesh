package engine

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"network-mesh/internal/config"
)

func TestParseWanted(t *testing.T) {
	for in, want := range map[string]Why{
		"nas":                           {Host: "nas"},
		" NAS:5000 ":                    {Host: "nas", Port: 5000},
		"nas/photo":                     {Host: "nas"},
		"https://a.example.com/x?y=1#z": {Host: "a.example.com", Port: 443, URL: "https://a.example.com/x?y=1"},
		"http://10.0.0.2:8080":          {Host: "10.0.0.2", Port: 8080, URL: "http://10.0.0.2:8080"},
		"ssh://nas":                     {Host: "nas", Port: 22},
		"[fd7a::1]:22":                  {Host: "fd7a::1", Port: 22},
		"fd7a::1":                       {Host: "fd7a::1"},
	} {
		if got, ok := parseWanted(in); !ok || got.Host != want.Host || got.Port != want.Port || got.URL != want.URL {
			t.Errorf("%q: %+v %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "a b", "nas:0", "nas:99999", "nas:x", "http://", "http://nas:x/"} {
		if got, ok := parseWanted(in); ok {
			t.Errorf("%q: %+v", in, got)
		}
	}
}

func hasStep(w Why, key, state, code string) bool {
	return slices.ContainsFunc(w.Steps, func(s Step) bool { return s.Key == key && s.State == state && s.Code == code })
}

func TestWhy(t *testing.T) {
	old := hasInternet
	hasInternet = func(context.Context) bool { return false }
	t.Cleanup(func() { hasInternet = old })
	l := newLab(t)
	m := newManager(t, l, t.TempDir())
	waitOn(t, m, 2, "w", "h")
	why := func(address, network string) Why {
		t.Helper()
		w, err := m.Why(t.Context(), address, network)
		if err != nil {
			t.Fatal(address, err)
		}
		return w
	}
	check := func(address, network, net string, steps ...string) Why {
		t.Helper()
		w := why(address, network)
		if w.Net != net {
			t.Errorf("%s: network %q of %q", address, w.Net, w.Nets)
		}
		for i := 0; i < len(steps); i += 3 {
			if !hasStep(w, steps[i], steps[i+1], steps[i+2]) {
				t.Errorf("%s: no %v in %+v", address, steps[i:i+3], w.Steps)
			}
		}
		return w
	}
	check("http://nas/", "", "h", "net", "ok", "on", "find", "ok", "found", "port", "ok", "open", "web", "fail", "error", "access", "warn", "off")
	if w := check("nas:5000", "", "h", "port", "fail", "closed"); !slices.Equal(w.Open, []uint16{80}) {
		t.Errorf("open ports %v", w.Open)
	}
	// Tailscale begins through the relay and finds the direct way a little later.
	eventually(t, "a direct way", func() error {
		if w := why("server", ""); !hasStep(w, "path", "ok", "direct") {
			return fmt.Errorf("%+v", w.Steps)
		}
		return nil
	})
	if w := check("server", "", "w", "path", "ok", "direct"); !slices.Equal(w.Open, []uint16{80}) {
		t.Errorf("open ports %v", w.Open)
	}
	check("nas.home.tsm:81", "", "h", "port", "ok", "open")
	check(ip4(l.workServer)+":80", "w", "w", "port", "ok", "open")
	check("nas:80", "w", "w", "find", "fail", "missing")
	check("no-such-thing", "", "", "find", "fail", "nowhere")

	update(t, m, func(c *config.Config) { c.Profiles[1].Enabled = false })
	eventually(t, "the network is off", func() error { // it takes a moment to stop
		w, err := m.Why(t.Context(), "nas.home-net."+labZone, "")
		if err == nil && !hasStep(w, "net", "fail", "off") {
			err = fmt.Errorf("%+v", w.Steps)
		}
		return err
	})
	check("nas.home-net."+labZone, "", "h", "net", "fail", "off")
	if _, err := m.Why(t.Context(), "a b", ""); err == nil {
		t.Error("a bad address is fine")
	}
}

func TestWhyThrough(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root for adapters")
	}
	otherVPN(t, "nmtc", "from C")
	otherVPN(t, "nmtd", "from D")
	// The app tells adapters apart by the computer's address there.
	for _, a := range []string{"del 10.77.0.2/24", "add 10.77.0.3/24"} {
		if out, err := exec.Command("ip", append([]string{"addr"}, append(strings.Fields(a), "dev", "nmtd")...)...).CombinedOutput(); err != nil {
			t.Skipf("%v %s", err, out)
		}
	}
	m, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	var w Why
	eventually(t, "the site opens", func() (err error) {
		if w, err = m.Why(t.Context(), "http://10.77.0.1/", ""); err == nil && (len(w.Nets) != 2 || !hasStep(w, "web", "ok", "answers")) {
			err = fmt.Errorf("%+v", w)
		}
		return err
	})
	// Both have the same addresses, so the programs get to only one of them.
	taken := 0
	for _, n := range w.Nets {
		w, err := m.Why(t.Context(), "http://10.77.0.1/", n)
		if err != nil || !hasStep(w, "web", "ok", "answers") {
			t.Errorf("%+v %v", w, err)
		}
		if hasStep(w, "access", "fail", "taken") {
			taken++
		}
	}
	if taken != 1 {
		t.Errorf("%d of 2 are out of reach", taken)
	}
}
