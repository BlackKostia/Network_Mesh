package vpn

import (
	"errors"
	"slices"

	"network-mesh/internal/launchd"
	"network-mesh/internal/netbird"
)

func needsHere(vpns []VPN) map[string]Need {
	return needs(vpns, []string{"openvpn", "wireguard", "zerotier", "netbird"}, func(kind string) bool {
		switch kind {
		case "openvpn":
			return slices.ContainsFunc([]string{"/Applications/OpenVPN Connect.app", "/Applications/OpenVPN Connect/OpenVPN Connect.app", "/Applications/Tunnelblick.app"}, exists)
		case "wireguard":
			return slices.ContainsFunc([]string{"/Applications/WireGuard.app", "/opt/homebrew/bin/wg-quick", "/usr/local/bin/wg-quick"}, exists)
		case "zerotier":
			return slices.ContainsFunc(vpns, func(v VPN) bool { return v.ID == "zt:" })
		}
		return netbird.Installed()
	})
}

// startNetBird leaves it to launchd: members of the group admin can change the
// program in /Applications without a password, so root must not run it here.
func startNetBird() error { return launchd.Wake("netbird") }

// On a Mac the user installs programs: most come from the App Store.
func source(string) string { return "" }

func install(_, _ string) error { return errors.New("bad request") }
