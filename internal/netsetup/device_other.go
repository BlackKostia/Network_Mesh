//go:build !darwin

package netsetup

// Device is the name of the virtual adapter.
const Device = "tsmany0"

// CanForward reports whether devices of other networks can use the adapter.
const CanForward = true

// Kind says what an adapter is, if its name does not tell.
func Kind(string) string { return "" }
