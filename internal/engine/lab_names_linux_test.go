package engine

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestLabNames(t *testing.T) {
	if os.Getenv("LAB_NAMES") == "" {
		t.Skip()
	}
	l := realLab(t)
	a := newApp(t, l)
	b0, _ := os.ReadFile("/etc/hosts")
	hosts := string(b0)
	read := func() string { b, _ := os.ReadFile("/etc/hosts"); return string(b) }
	a.must("allapps", map[string]bool{"Enabled": true}, nil)
	a.run("permit")
	shell(`sudo mkdir -p /etc/systemd/system/network-mesh-names.service.d; printf '[Unit]\nStartLimitIntervalSec=0\n' | sudo tee /etc/systemd/system/network-mesh-names.service.d/x.conf; sudo systemctl daemon-reload; sudo systemctl log-level debug`)
	bad := 0
	n := 0
	for end := time.Now().Add(8 * time.Minute); time.Now().Before(end) && bad < 3; n++ {
		if n%3 == 0 { // as in the real test: right after a new start of the app
			a.kill()
			time.Sleep(4 * time.Second)
			a.start()
			a.ready()
		}
		eventually(t, "names", func() error {
			if strings.Contains(read(), "nas.home.tsm") {
				return nil
			}
			return os.ErrNotExist
		})
		time.Sleep(time.Duration(n%5) * 100 * time.Millisecond)
		start := time.Now()
		shell("sudo systemctl kill -s KILL network-mesh-names.service")
		clean := false
		seen := ""
		for time.Since(start) < 3*time.Second {
			if seen = read(); seen == hosts {
				clean = true
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if !clean {
			bad++
			t.Logf("BAD round %d\n%s\n%s\n%s", n, seen, shell("systemctl show network-mesh-names.service -p Result,ExecStopPost,ExecMainStatus,ActiveState,ExecMainStartTimestamp"),
				shell("sudo journalctl --no-pager -o short-precise -n 400 | grep -i 'names\\|network-mesh\\|clean\\|kill' | tail -120"))
		}
	}
	t.Logf("RESULT rounds %d bad %d", n, bad)
	t.Log("CLEANERS KILLED ", shell("sudo journalctl --no-pager | grep -c 'names.service: Control process exited, code=killed'"))
}
