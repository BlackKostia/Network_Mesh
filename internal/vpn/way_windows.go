package vpn

import (
	"os"
	"path/filepath"

	"golang.zx2c4.com/wireguard/windows/conf/dpapi"
)

// FileOf returns the configuration of an OpenVPN connection, which may be in a
// folder of this user.
func FileOf(id string) string {
	if m, name := split(id); m == "ovpn" {
		return openvpnFiles()[name]
	}
	return ""
}

// WayOf tells how a VPN gets out. file is what FileOf has returned to the user.
// Only the system's own account can read the files of WireGuard.
func WayOf(id, file string) (Way, error) {
	m, name := split(id)
	switch {
	case m == "ovpn" && filepath.IsAbs(file):
		b, err := os.ReadFile(file)
		return Way{Servers: openvpnServers(string(b))}, err // Adapters finds them
	case m == "wg" && nameRE.MatchString(name):
		file := wireguardFile(name)
		b, err := os.ReadFile(file)
		if err != nil {
			return Way{}, err
		}
		if filepath.Ext(file) == ".dpapi" {
			if b, err = dpapi.Decrypt(b, name); err != nil {
				return Way{}, err
			}
		}
		return Way{[]string{name}, wireguardServers(string(b))}, nil
	}
	return Way{}, errUnknown
}
