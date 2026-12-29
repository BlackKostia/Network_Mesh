package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"network-mesh/internal/netsetup"
)

// TestRealNamesFile needs a computer without systemd-resolved. NM_HOME_NAME is a
// name that only its own name server knows. It has to open all the time, and
// nothing about names may be left behind, however the program ends.
func TestRealNamesFile(t *testing.T) {
	realExe(t)
	home := os.Getenv("NM_HOME_NAME")
	if home == "" {
		t.Skip("NM_HOME_NAME is not set")
	}
	read := func(name string) string {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Error(err)
		}
		return string(b)
	}
	hosts, servers := read("/etc/hosts"), read("/etc/resolv.conf")
	usual := func(when string) {
		t.Helper()
		if _, err := net.LookupHost(home); err != nil {
			t.Errorf("%s: %v", when, err)
		}
		if now := read("/etc/resolv.conf"); now != servers {
			t.Errorf("%s: other name servers:\n%s", when, now)
		}
		if now := read("/etc/hosts"); !strings.HasPrefix(now, hosts) {
			t.Errorf("%s: the hosts file lost something:\n%s", when, now)
		}
	}
	clean := func(when string) {
		t.Helper()
		start := time.Now()
		eventually(t, "the hosts file is as before "+when, func() error {
			if now := read("/etc/hosts"); now != hosts {
				return fmt.Errorf("%s", now)
			}
			return nil
		})
		t.Logf("clean %s after %v", when, time.Since(start).Round(100*time.Millisecond))
		usual(when)
	}

	l := realLab(t)
	a := newApp(t, l)
	works := func(when string) {
		t.Helper()
		start := time.Now()
		// Go remembers the file for 5 seconds, so look at the file itself.
		eventuallyLong(t, 2*time.Minute, "names in the file "+when, func() error {
			if now := read("/etc/hosts"); !strings.Contains(now, "nas.home.tsm") {
				return fmt.Errorf("%s", now)
			}
			return nil
		})
		eventually(t, "names "+when, func() error {
			var s State
			if err := a.call("state", nil, &s); err != nil {
				return err
			}
			if s.AllApps.State != "on" || s.AllApps.Names != "ok" || !s.AllApps.ByFile || !s.AllApps.NoShort {
				return fmt.Errorf("%+v", s.AllApps)
			}
			return nil
		})
		t.Logf("names %s after %v", when, time.Since(start).Round(100*time.Millisecond))
		expect(t, "full name "+when, "home-nas hi", osDial("tcp", "nas.home-net.example.net:80"))
		expect(t, "name with the network "+when, "home-nas-81 hi", osDial("tcp", "nas.home.tsm:81"))
		expect(t, "short name "+when, "work-server hi", osDial("tcp", "server.tsm:80"))
		expect(t, "udp "+when, "udp hi", osDial("udp", "nas.home-net.example.net:53"))
		usual(when)
	}
	a.must("allapps", map[string]bool{"Enabled": true}, nil)
	a.run("permit")
	works("at first")
	if out := shell("ping -c1 -W5 nas.home.tsm && getent ahosts nas.home.tsm"); strings.Contains(out, "[exit") {
		t.Errorf("other programs: %s", out)
	}

	// Nobody types a password for a device that comes later.
	l.home.device(t, "camera")
	eventually(t, "a new device", func() error {
		_, err := net.LookupHost("camera.home.tsm")
		return err
	})

	// The administrator takes the names back while the app is connected.
	plan := netsetup.Applied()
	apply := func(p netsetup.Plan) {
		t.Helper()
		b, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		c := exec.Command("sudo", "/usr/bin/network-mesh", "helper")
		c.Stdin = bytes.NewReader(b)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	less := plan
	less.Short = ""
	less.Domains = slices.DeleteFunc(slices.Clone(plan.Domains), func(d string) bool { return d == AliasZone })
	if len(less.Domains) != len(plan.Domains)-1 {
		t.Fatalf("%+v", plan)
	}
	apply(less)
	for range 8 { // the app asks again meanwhile
		if now := read("/etc/hosts"); strings.Contains(now, ".tsm") {
			t.Fatalf("names of the old plan:\n%s", now)
		}
		time.Sleep(time.Second)
	}
	apply(plan)
	works("with the plan again")

	a.kill()
	clean("after a crash of the program")
	a.start()
	a.ready()
	works("after a new start")

	crash := func(when string) {
		t.Helper()
		t.Log(shell("sudo systemctl kill -s KILL network-mesh-names.service"))
		clean(when)
		works(when)
	}
	crash("after a crash of the service")
	// Such a kill sometimes takes the cleaning that follows along with it. Then the
	// service cleans when systemd starts it again.
	const drop = "/run/systemd/system/network-mesh-names.service.d"
	undo := "sudo rm -rf " + drop + "; sudo systemctl daemon-reload"
	t.Cleanup(func() { shell(undo) })
	t.Log(shell("sudo mkdir -p " + drop + " && printf '[Service]\\nExecStopPost=\\n' | sudo tee " + drop + "/test.conf && sudo systemctl daemon-reload"))
	if out := shell("systemctl show -p ExecStopPost network-mesh-names.service"); strings.Contains(out, "clean") {
		t.Errorf("still cleans at the end: %s", out)
	}
	crash("after a crash without the cleaning")
	t.Log(shell(undo))

	a.must("allapps", map[string]bool{"Enabled": false}, nil)
	clean("turned off")
	a.must("allapps", map[string]bool{"Enabled": true}, nil)
	works("turned on again")
	a.must("allapps", map[string]bool{"Enabled": false, "Remove": true}, nil)
	a.run("permit")
	clean("removed")
	if out := shell("systemctl list-unit-files 'network-mesh-names*' --no-legend; ls /run/network-mesh-names.sock 2>/dev/null; true"); out != "" {
		t.Errorf("left behind: %s", out)
	}
}

func eventuallyLong(t *testing.T, limit time.Duration, what string, f func() error) {
	t.Helper()
	var err error
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(time.Second) {
		if err = f(); err == nil {
			return
		}
	}
	t.Fatalf("%s: %v", what, err)
}
