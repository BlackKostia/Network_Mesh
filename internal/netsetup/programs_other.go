//go:build !windows

package netsetup

import "net/netip"

// CanSteer tells whether single programs can go their own way through an
// adapter for all of them. Linux gives each its own instead.
const CanSteer = false

func validProgram(string) bool { return false }

// WayTo is only for Windows.
func WayTo(netip.Addr) (string, bool) { return "", false }
