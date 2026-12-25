//go:build !linux && !windows && !darwin

package engine

import (
	"context"
	"net/netip"
	"os/exec"
	"time"
)

const neighborsFor = time.Minute

func neighbors() ([]neighbor, []netip.Addr) { return nil, nil }

func pingOutput(ctx context.Context, _ system, ip netip.Addr) string {
	out, _ := exec.CommandContext(ctx, "ping", "-n", "-c", "1", ip.String()).Output()
	return string(out)
}
