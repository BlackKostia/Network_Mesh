package vpn

import (
	"os"
	"path/filepath"
	"strings"
)

// UserServers is for systems where a configuration belongs to a user.
func UserServers(string) ([]Server, error) { return nil, nil }

// WayOf tells how a VPN gets out. It needs the administrator's rights.
func WayOf(id string) (Way, error) {
	m, name := split(id)
	if m == "nm" {
		if !uuidRE.MatchString(name) {
			return Way{}, errUnknown
		}
		_, p, err := load(name)
		if err != nil {
			return Way{}, err
		}
		s := p.settings(id)
		if s.WireGuard != nil {
			// NetworkManager lets those who sit at the computer change it.
			w := Way{Devs: []string{s.WireGuard.Interface}, ByUser: true}
			for _, peer := range s.WireGuard.Peers {
				w.Servers = append(w.Servers, wireguardServers("Endpoint="+peer.Endpoint)...)
			}
			return w, nil
		}
		if s.Kind != "OpenVPN" {
			return Way{}, errUnknown
		}
		return Way{[]string{"tun*", "tap*"}, remoteServers(s.Remote, s.Options["port"], s.Options["proto-tcp"] == "yes"), true}, nil
	}
	u, ok := units[m]
	if !ok || !nameRE.MatchString(name) {
		return Way{}, errUnknown
	}
	b, err := os.ReadFile(filepath.Join(root, u.dir, name+".conf"))
	if err != nil {
		return Way{}, err
	}
	if m == "wg" {
		return Way{Devs: []string{name}, Servers: wireguardServers(string(b))}, nil
	}
	w := Way{Devs: []string{"tun*", "tap*"}, Servers: openvpnServers(string(b))}
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "dev" && f[1] != "tun" && f[1] != "tap" {
			w.Devs = []string{f[1]} // it has a name of its own
		}
	}
	return w, nil
}
