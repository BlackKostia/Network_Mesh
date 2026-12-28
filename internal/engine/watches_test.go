package engine

import (
	"os"
	"os/exec"
	"testing"
	"time"

	"network-mesh/internal/config"
)

func TestWatches(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root for adapters")
	}
	otherVPN(t, "nmtw", "hello")
	old := []time.Duration{watchTick, watchFirst, watchAgain, watchBad, watchGood}
	watchTick, watchFirst, watchAgain, watchBad, watchGood = 50*time.Millisecond, 50*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond, 200*time.Millisecond
	m, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		m.Close()
		watchTick, watchFirst, watchAgain, watchBad, watchGood = old[0], old[1], old[2], old[3], old[4]
	})
	if err := m.Update(func(c *config.Config) error {
		c.Watches = []config.Watch{
			{ID: "site", Net: "if:nmtw", Host: "http://10.77.0.1/page"},
			{ID: "ping", Net: "if:nmtw", Host: "10.77.0.1"},
			{ID: "closed", Net: "if:nmtw", Host: "10.77.0.1:81"},
			{ID: "away", Net: "if:nmtx", Host: "10.77.0.1"},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	is := func(want map[string]string) {
		t.Helper()
		got := map[string]string{}
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			same := true
			for _, w := range m.State().Watches {
				got[w.ID] = w.State
				if w.Step != nil {
					got[w.ID] += " " + w.Step.Key
				}
				same = same && got[w.ID] == want[w.ID]
			}
			if same {
				return
			}
		}
		t.Fatalf("%v, want %v", got, want)
	}
	is(map[string]string{"site": "ok", "ping": "ok", "closed": "bad port", "away": "off"})
	run := func(args ...string) {
		if out, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", args, out)
		}
	}
	run("-n", "nmtest-nmtw", "addr", "del", "10.77.0.1/24", "dev", "far")
	is(map[string]string{"site": "bad port", "ping": "bad path", "closed": "bad port", "away": "off"})
	run("-n", "nmtest-nmtw", "addr", "add", "10.77.0.1/24", "dev", "far")
	is(map[string]string{"site": "ok", "ping": "ok", "closed": "bad port", "away": "off"})
	run("link", "del", "nmtw")
	is(map[string]string{"site": "off", "ping": "off", "closed": "off", "away": "off"})
}
