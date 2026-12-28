//go:build !windows

package vault

// ForgetService does nothing here: the place for the time before sign-in stays,
// because some secrets may have no other one.
func ForgetService(string) error { return nil }
