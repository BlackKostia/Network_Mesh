package engine

import (
	"os"
	"strings"
	"testing"
	"time"
)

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
