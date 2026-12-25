package engine

import (
	"context"
	"encoding/hex"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"time"
)

const neighborsFor = 3 * time.Second

func neighbors() ([]neighbor, []netip.Addr) {
	arp, _ := os.ReadFile("/proc/net/arp")
	routes, _ := os.ReadFile("/proc/net/route")
	return parseARP(string(arp)), parseGateways(string(routes))
}

// parseARP reads lines such as
// "192.168.1.1 0x1 0x2 aa:bb:cc:dd:ee:ff * wlan0".
func parseARP(text string) (out []neighbor) {
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) != 6 || f[2] == "0x0" || f[3] == "00:00:00:00:00:00" {
			continue
		}
		if ip, err := netip.ParseAddr(f[0]); err == nil {
			out = append(out, neighbor{f[5], ip, parseMAC(f[3])})
		}
	}
	return out
}

func parseGateways(text string) (out []netip.Addr) {
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) < 3 || f[1] != "00000000" || f[2] == "00000000" {
			continue
		}
		if b, err := hex.DecodeString(f[2]); err == nil && len(b) == 4 {
			out = append(out, netip.AddrFrom4([4]byte{b[3], b[2], b[1], b[0]}))
		}
	}
	return out
}

func pingOutput(ctx context.Context, s system, ip netip.Addr) string {
	args := []string{"-n", "-c", "1", "-W", "3"}
	if s.iface != "" {
		args = append(args, "-I", s.iface)
	}
	out, _ := exec.CommandContext(ctx, "ping", append(args, ip.String())...).Output()
	return string(out)
}
