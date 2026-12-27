package pocket

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestWinLab is an experiment: a server whose networks exist only in this process.
func TestWinLab(t *testing.T) {
	dir := os.Getenv("OVLAB")
	if dir == "" {
		t.Skip()
	}
	u, file := newOpenVPN(t, []netip.Prefix{netip.MustParsePrefix("10.50.0.0/24")}, "plant.example")
	host(t, u, "10.8.0.1", "gateway", "plant.example")
	host(t, u, "10.50.0.5", "inside", "")
	os.WriteFile(filepath.Join(dir, "lab.ovpn"), []byte(file), 0o600)
	for i := 0; i < 900; i++ {
		if _, err := os.Stat(filepath.Join(dir, "done")); err == nil {
			return
		}
		time.Sleep(time.Second)
	}
}
