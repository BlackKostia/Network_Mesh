//go:build !linux && !windows && !darwin

package netsetup

// Counters is not available on this system.
func Counters([]string) []Counter { return nil }
