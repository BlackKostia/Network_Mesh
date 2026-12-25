// Package sysproxy tells the system, and through it the browsers, to take
// proxy settings from this program's auto-configuration file. It changes only
// settings of the user, so it needs no administrator rights.
package sysproxy

import (
	"net/url"

	"tailscale-many/internal/config"
)

// ours reports whether an auto-configuration address belongs to this program.
// The query changes with the contents of the file.
func ours(addr string) bool {
	u, err := url.Parse(addr)
	return err == nil && u.Scheme == "http" && u.Hostname() == "127.0.0.1" && u.Path == "/proxy.pac"
}

// Enabled reports whether the system uses this program's file, and its address.
func Enabled() (addr string, ok bool) {
	addr, _ = current()
	return addr, ours(addr)
}

// Enable makes the system use the file at addr. It does not replace proxy
// settings that somebody else has made.
func Enable(addr string) error {
	have, other := current()
	if other || have != "" && !ours(have) {
		return &config.Error{Code: "other_proxy"}
	}
	return set(addr)
}

// Disable undoes Enable.
func Disable() error {
	if _, ok := Enabled(); !ok {
		return nil
	}
	return set("")
}
