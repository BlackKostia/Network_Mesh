//go:build !linux && !windows

package netsetup

// Counters is not available on this system.
func Counters([]string) []Counter { return nil }
