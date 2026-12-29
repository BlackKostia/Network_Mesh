//go:build !windows

package vpn

// Share is only needed on Windows.
func Share(string, string, bool) error { return nil }

// EndTwin is only for Windows, too.
func EndTwin(string, string) error { return errUnknown }

// RunService is only for Windows.
func RunService([]string) error { return errUnknown }
