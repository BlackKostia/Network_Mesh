package engine

import (
	"context"
	"net/netip"
	"os/exec"
	"strings"
	"time"
)

const neighborsFor = 20 * time.Second // it starts programs

func neighbors() ([]neighbor, []netip.Addr) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	arp, _ := exec.CommandContext(ctx, "/usr/sbin/arp", "-an").Output()
	route, _ := exec.CommandContext(ctx, "/sbin/route", "-n", "get", "default").Output()
	return parseARP(string(arp)), parseGateway(string(route))
}

// parseARP reads lines such as
// "? (192.168.1.1) at aa:bb:cc:dd:ee:ff on en0 ifscope [ethernet]".
func parseARP(text string) (out []neighbor) {
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) < 6 || f[2] != "at" || f[4] != "on" || f[3] == "(incomplete)" || f[3] == "ff:ff:ff:ff:ff:ff" {
			continue
		}
		if ip, err := netip.ParseAddr(strings.Trim(f[1], "()")); err == nil && !ip.IsMulticast() {
			out = append(out, neighbor{f[5], ip, parseMAC(f[3])})
		}
	}
	return out
}

func parseGateway(text string) []netip.Addr {
	for line := range strings.Lines(text) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "gateway: "); ok {
			if ip, err := netip.ParseAddr(v); err == nil {
				return []netip.Addr{ip}
			}
		}
	}
	return nil
}

func pingOutput(ctx context.Context, s system, ip netip.Addr) string {
	args := []string{"-n", "-c", "1", "-t", "3"}
	if ips := s.listenIPs(); s.iface != "" && ip.Is4() && ips[0].Is4() {
		args = append(args, "-S", ips[0].String())
	}
	out, _ := exec.CommandContext(ctx, "/sbin/ping", append(args, ip.String())...).Output()
	return string(out)
}
