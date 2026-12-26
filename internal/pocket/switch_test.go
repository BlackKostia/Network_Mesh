package pocket

import (
	"math/rand/v2"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"tailscale.com/net/netns"
	"tailscale.com/tstest/integration"
	"tailscale.com/types/logger"
)

// However fast the switch is turned, a plan that agrees with it comes soon,
// also while networks are still starting or ending.
func TestSwitch(t *testing.T) {
	netns.SetEnabled(false)
	derp := integration.RunDERPAndSTUN(t, logger.Discard, labIP)
	work := newTailnet(t, derp, "work-net.ts.net")
	_, wgFile, _ := newWireGuard(t, "10.50.0.2", "10.50.0.0/24", "10.50.0.5")
	_, ovFile := newOpenVPN(t, []netip.Prefix{netip.MustParsePrefix("10.60.0.0/24")}, "plant.example")
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "zerotier"), 0o700)
	m := newManager(t, dir)
	phoneApps(t, m)
	add(t, m, Net{Name: "Робота", Kind: KindTailscale, Server: work})
	add(t, m, Net{Name: "Офіс", Kind: KindWireGuard, Conf: wgFile})
	add(t, m, Net{Name: "Завод", Kind: KindOpenVPN, Conf: ovFile, User: "kostia", Password: "secret word"})
	if os.Getenv("SWITCH_ZT") != "" {
		add(t, m, Net{Name: "Друзі", Kind: KindZeroTier, NetworkID: "8056c2e21c000001"})
	}
	gen, end := 0, time.Now().Add(20*time.Second)
	for turns := 0; time.Now().Before(end); turns++ {
		on := turns%2 == 0
		if on {
			gen = 0 // the app begins anew, too
		}
		call(t, m, "power", map[string]any{"on": on})
		if rand.N(3) == 0 {
			go m.Moved()
		}
		if on && rand.N(4) == 0 { // the system takes the device away
			if p, _ := m.WaitPlan(0); p.On {
				w := &wire{closed: make(chan struct{})}
				w.Close()
				m.SetTUN(w)
				if p, _ = m.WaitPlan(p.Gen); !p.On {
					t.Fatal("no new plan after the device was lost")
				}
			}
		}
		if rand.N(3) > 0 {
			got := make(chan Plan, 1)
			start := time.Now()
			go func() { p, _ := m.WaitPlan(gen); got <- p }()
			select {
			case p := <-got:
				if p.On != on {
					t.Fatalf("turned to %v, the plan says %v", on, p.On)
				}
				gen = p.Gen
				if d := time.Since(start); d > time.Second {
					t.Errorf("turn %d: the plan came after %v", turns, d)
				}
			case <-time.After(15 * time.Second):
				b := make([]byte, 1<<20)
				t.Fatalf("turn %d to %v: no plan\n%s", turns, on, b[:runtime.Stack(b, true)])
			}
		}
		m.State()
		time.Sleep(time.Duration(rand.N(400)) * time.Millisecond)
	}
}
