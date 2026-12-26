package engine

import (
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

// TestKeep checks that a phone stays in the list when the system forgets it,
// and leaves it in another network.
func TestKeep(t *testing.T) {
	at := func(ip string, mac byte) neighbor {
		return neighbor{"nm-test0", netip.MustParseAddr(ip), [6]byte{0xda, 5: mac}}
	}
	router, phone := at("192.168.1.1", 1), at("192.168.1.100", 2)
	start := time.Now()
	n := &nearby{gates: []netip.Addr{router.ip}}
	step := func(after time.Duration, seen ...neighbor) int {
		n.at, n.seen = start.Add(after), seen
		return len(n.keep(n.at))
	}
	for _, c := range []struct {
		about string
		after time.Duration
		seen  []neighbor
		gone  int
	}{
		{"both are there", 0, []neighbor{router, phone}, 0},
		{"the phone sleeps", time.Minute, []neighbor{router}, 1},
		{"everything is quiet", 2 * time.Minute, nil, 2},
		{"the phone is back", 3 * time.Minute, []neighbor{router, phone}, 0},
		{"it has a new address", 4 * time.Minute, []neighbor{router, at("192.168.1.101", 2)}, 0},
		{"another network", 5 * time.Minute, []neighbor{at("192.168.1.1", 9)}, 0},
		{"the next day", 24 * time.Hour, nil, 0},
	} {
		if got := step(c.after, c.seen...); got != c.gone {
			t.Errorf("%s: %d are gone, not %d", c.about, got, c.gone)
		}
	}
}

// TestRealNearby looks around in a real network. Its answers are for a person
// to read, because only a person knows what is there.
func TestRealNearby(t *testing.T) {
	if os.Getenv("NEARBY_TEST") == "" {
		t.Skip("set NEARBY_TEST to ask the devices of this network")
	}
	m, start := &Manager{}, time.Now()
	m.LookNearby(t.Context())
	if took := time.Since(start); took > 15*time.Second {
		t.Errorf("it took %v", took)
	}
	seen, gates := neighbors()
	t.Logf("neighbours %v, gateways %v", seen, gates)
	for _, d := range m.nearby.list() {
		t.Logf("%+v", d)
	}
	for ip := range strings.FieldsSeq(os.Getenv("NEARBY_SEEK")) {
		start := time.Now()
		s, err := m.SeekNearby(t.Context(), ip)
		t.Logf("%s: %+v %v after %v", ip, s, err, time.Since(start).Round(time.Second/10))
	}
}
