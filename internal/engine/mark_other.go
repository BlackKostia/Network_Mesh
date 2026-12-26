//go:build !windows && !darwin

package engine

// markForeign has nothing to do here: a file that arrives cannot be started
// until the user allows it.
func markForeign(string) {}
