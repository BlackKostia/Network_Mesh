//go:build !windows

package vpn

// SetOnly is only for Windows: elsewhere two VPNs do not close each other out.
func SetOnly(string, string, bool) error { return errUnknown }

// EndTwin is only for Windows, too.
func EndTwin(string, string) error { return errUnknown }

// RunService is only for Windows.
func RunService([]string) error { return errUnknown }
