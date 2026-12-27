package vpn

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.zx2c4.com/wireguard/windows/conf/dpapi"
)

// UserServers returns the servers of a connection of the OpenVPN program. Its file belongs to
// the user, so only the user reads it, and nil means that it is not such a VPN.
func UserServers(id string) ([]Server, error) {
	m, name := split(id)
	if _, ours := findOwnOpenVPN(name); m != "ovpn" || ours {
		return nil, nil
	}
	f, err := os.Open(openvpnFiles()[name])
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	return append([]Server{}, openvpnServers(string(b))...), err
}

// WayOf tells how a VPN gets out. Only the system's own account can read the
// files of WireGuard.
func WayOf(id string) (Way, error) {
	m, name := split(id)
	if o, ours := findOwnOpenVPN(name); m == "ovpn" && ours {
		b, err := os.ReadFile(o.dir(openvpnConf))
		if err != nil {
			return Way{}, err
		}
		return Way{Servers: openvpnServers(string(b))}, nil
	}
	if m != "wg" || !nameRE.MatchString(name) {
		return Way{}, errUnknown
	}
	file, others := wireguardFile(name), false
	if file == "" {
		file, _ = serviceFile(name)
		if others = true; !localRE.MatchString(file) { // another computer could keep us waiting
			return Way{}, errUnknown
		}
	}
	f, err := os.Open(file)
	if err != nil {
		return Way{}, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return Way{}, err
	}
	if strings.EqualFold(filepath.Ext(file), ".dpapi") {
		if b, err = dpapi.Decrypt(b, name); err != nil {
			return Way{}, err
		}
	}
	return Way{Devs: []string{name}, Servers: wireguardServers(string(b)), ByUser: others}, nil
}

// localRE is a whole path on a drive.
var localRE = regexp.MustCompile(`^[A-Za-z]:\\[^:]+$`)
