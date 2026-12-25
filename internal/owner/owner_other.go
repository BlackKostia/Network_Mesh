//go:build !linux && !darwin && !windows

package owner

import "net/netip"

func mine(_, _ netip.AddrPort) bool { return true }
