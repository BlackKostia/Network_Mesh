package engine

import (
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/publicsuffix"
	"tailscale.com/net/tsaddr"

	"network-mesh/internal/config"
)

// The server of a network decides what its devices are called and which
// addresses they have. As long as the user names the network, that is its own
// business. But where the app picks the network by a name, one network must
// not be able to take over the names of another one or of the internet.

const officialZone = "ts.net"

// official reports whether a login server belongs to Tailscale, which alone
// gives out names in officialZone. Tests replace it.
var official = func(controlURL string) bool {
	if controlURL == "" {
		return true
	}
	u, err := url.Parse(controlURL)
	return err == nil && u.Scheme == "https" && (u.Hostname() == "tailscale.com" || strings.HasSuffix(u.Hostname(), ".tailscale.com"))
}

// within reports whether name is zone or a name inside it.
func within(name, zone string) bool {
	return zone != "" && (name == zone || strings.HasSuffix(name, "."+zone))
}

// mayHold reports whether the profile with this ID may answer for all names
// that end with suffix.
func mayHold(c *config.Config, id, suffix string) bool {
	labels := strings.Split(suffix, ".")
	if len(suffix) > 253 || slices.ContainsFunc(labels, func(l string) bool { return !config.ValidLabel(l) }) {
		return false
	}
	i := slices.IndexFunc(c.Profiles, func(p config.Profile) bool { return p.ID == id })
	if i < 0 || within(suffix, AliasZone) || within(suffix, "arpa") {
		return false
	}
	p := c.Profiles[i]
	if within(suffix, officialZone) {
		if suffix == officialZone || !official(p.ControlURL) {
			return false
		}
	} else if zone, icann := publicsuffix.PublicSuffix(suffix); zone == suffix && (icann || len(labels) > 1) {
		return false // such as "com" or "co.uk"
	}
	// The first network that had a name keeps it, also while it is off. The
	// same server may show one network to two accounts.
	for j, o := range c.Profiles {
		if o.ID != id && o.ControlURL != p.ControlURL && (within(suffix, o.LastSuffix) || within(o.LastSuffix, suffix)) &&
			(p.LastSuffix != suffix || j < i) {
			return false
		}
	}
	return true
}

// speaksFor reports whether a full name of a device in network p counts when
// nobody has said which network is meant. Devices that others share with a
// tailnet keep their own names in officialZone.
func speaksFor(p config.Profile, host string) bool {
	return within(host, p.LastSuffix) || official(p.ControlURL) && within(host, officialZone)
}

// ownsIP reports whether an address of a device counts in the same case.
// Devices have addresses from Tailscale's ranges, on other servers too.
func ownsIP(ip netip.Addr) bool { return tsaddr.IsTailscaleIP(ip) }
