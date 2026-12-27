package vpn

import (
	"os"
	"path/filepath"
	"strings"
)

// FileOf is for systems where a configuration belongs to a user.
func FileOf(string) string { return "" }

// WayOf tells how a VPN gets out. It needs the administrator's rights.
func WayOf(id, _ string) (Way, error) {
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
			w := Way{Devs: []string{s.WireGuard.Interface}}
			for _, peer := range s.WireGuard.Peers {
				w.Servers = append(w.Servers, wireguardServers("Endpoint="+peer.Endpoint)...)
			}
			return w, nil
		}
		if s.Kind != "OpenVPN" {
			return Way{}, errUnknown
		}
		return Way{[]string{"tun*", "tap*"}, remoteServers(s.Remote, s.Options["port"], s.Options["proto-tcp"] == "yes")}, nil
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
		return Way{[]string{name}, wireguardServers(string(b))}, nil
	}
	w := Way{[]string{"tun*", "tap*"}, openvpnServers(string(b))}
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "dev" && f[1] != "tun" && f[1] != "tap" {
			w.Devs = []string{f[1]} // it has a name of its own
		}
	}
	return w, nil
}
