// Package vpn turns other VPNs of the computer on and off: WireGuard, OpenVPN,
// ZeroTier and NetBird. It also changes the settings of those that exist.
package vpn

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"network-mesh/internal/ovpn"
)

// VPN is one connection of another program.
type VPN struct {
	ID   string `json:"id"` // "<manager>:<name>"
	Kind string `json:"kind"`
	Name string `json:"name"`
	On   bool   `json:"on"`
	// Starting means that it is on only as far as the system is concerned, and
	// may still fail.
	Starting bool `json:"starting,omitempty"`
	// Fixed means that another program holds the connection, so that it can only
	// be shown.
	Fixed bool `json:"fixed,omitempty"`
	// System means that it belongs to another program, Tailscale's own or
	// NetBird, which keeps its settings. It is only turned on and off here.
	System bool `json:"system,omitempty"`
	// Login means that somebody has to sign in before it can be turned on.
	Login bool `json:"login,omitempty"`
	// Edit means that the settings can be changed here, and Open that another
	// window for them can be opened.
	Edit bool `json:"edit,omitempty"`
	// Ask means that even reading the settings takes the administrator.
	Ask  bool `json:"ask,omitempty"`
	Open bool `json:"open,omitempty"`
	// Remove means that the connection can be deleted here although its settings
	// cannot be changed.
	Remove bool `json:"remove,omitempty"`
	// CanOnly means that the connection can be left to chosen programs, and Only
	// that it is. See SetOnly.
	CanOnly bool `json:"canOnly,omitempty"`
	Only    bool `json:"only,omitempty"`
	// Moved is the port that another connection already had, so that this one
	// got another instead.
	Moved uint32 `json:"moved,omitempty"`
	// Auto is "yes" if the connection comes up by itself after a restart of the
	// computer, "no" if somebody has to turn it on, and empty if that is not known.
	Auto string `json:"auto,omitempty"`
	// Wait is what a connection is doing that is turned on but not connected
	// yet, in OpenVPN's words, and Asks what it wants to know before.
	Wait string         `json:"wait,omitempty"`
	Asks *ovpn.Question `json:"asks,omitempty"`
	// Saved means that a login is remembered.
	Saved bool `json:"saved,omitempty"`
	// Trial counts the seconds until a change that nobody confirms is undone.
	Trial int `json:"trial,omitempty"`
	// Twin means that a service of another program runs a connection with the
	// same name beside this one. See EndTwin.
	Twin bool `json:"twin,omitempty"`
	// Quiet means that something was sent, but nothing has come back so far.
	Quiet bool `json:"quiet,omitempty"`
	// Devs are the network adapters of a running connection, as far as known.
	Devs []string `json:"devs,omitempty"`
}

// List is what was found.
type List struct {
	VPNs []VPN `json:"vpns"`
	// Hidden means that there may be more, which only the administrator can see.
	Hidden bool `json:"hidden"`
	// CanImport means that Import works here.
	CanImport bool `json:"canImport"`
	// Needs are the programs that have to be installed or started before a
	// network of that kind can be added: "openvpn", "wireguard", "zerotier" or
	// "netbird".
	Needs map[string]Need `json:"needs"`
}

var errUnknown = errors.New("this VPN is not there any more")

// Names become part of a command that the administrator runs.
var nameRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_=+.-]{0,63}$`)

func autoOf(yes bool) string {
	if yes {
		return "yes"
	}
	return "no"
}

func split(id string) (manager, name string) {
	manager, name, _ = strings.Cut(id, ":")
	return
}

func sorted(l []VPN) []VPN {
	slices.SortFunc(l, func(a, b VPN) int {
		return strings.Compare(strings.ToLower(a.Kind+a.Name), strings.ToLower(b.Kind+b.Name))
	})
	return slices.CompactFunc(l, func(a, b VPN) bool { return a.ID == b.ID })
}
