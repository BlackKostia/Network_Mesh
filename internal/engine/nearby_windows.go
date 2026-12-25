package engine

import (
	"context"
	"net/netip"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const neighborsFor = 20 * time.Second // it starts a program

func quietly(ctx context.Context, name string, args ...string) string {
	c := exec.CommandContext(ctx, name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, _ := c.Output()
	return string(out)
}

func neighbors() ([]neighbor, []netip.Addr) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ifaces := map[netip.Addr]string{}
	for _, a := range systemAddrs() {
		ifaces[a.prefix.Addr()] = a.iface
	}
	return parseARP(quietly(ctx, "arp", "-a"), ifaces), nil
}

// parseARP reads the table in any language: a line that is not indented names
// the computer's own address, the others start with a neighbour's.
func parseARP(text string, ifaces map[netip.Addr]string) (out []neighbor) {
	iface := ""
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if line[0] != ' ' {
			iface = ""
			for _, w := range f {
				if ip, err := netip.ParseAddr(w); err == nil {
					iface = ifaces[ip]
				}
			}
			continue
		}
		ip, err := netip.ParseAddr(f[0])
		if err == nil && iface != "" && len(f) > 1 && f[1] != "ff-ff-ff-ff-ff-ff" {
			out = append(out, neighbor{iface, ip, parseMAC(f[1])})
		}
	}
	return out
}

func pingOutput(ctx context.Context, s system, ip netip.Addr) string {
	args := []string{"-n", "1", "-w", "3000"}
	if ips := s.listenIPs(); s.iface != "" && ip.Is4() && ips[0].Is4() {
		args = append(args, "-S", ips[0].String())
	}
	return quietly(ctx, "ping", append(args, ip.String())...)
}
