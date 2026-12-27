//go:build !windows

package vpn

import "network-mesh/internal/ovpn"

// Answer gives an OpenVPN connection what its server has asked for. Elsewhere
// the system asks by itself.
func Answer(string, ovpn.Answer) error { return errUnknown }

// ForgetLogin drops the login that a connection remembers.
func ForgetLogin(string) error { return errUnknown }

// RunOpenVPN is for Windows, where this program leads OpenVPN's engine.
func RunOpenVPN(string) error { return errUnknown }
