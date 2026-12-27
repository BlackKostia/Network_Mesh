//go:build !windows

package vpn

// RunTunnel is for Windows, where this program itself runs WireGuard.
func RunTunnel(string) error { return errUnknown }
