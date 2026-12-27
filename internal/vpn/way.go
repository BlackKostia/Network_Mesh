package vpn

import (
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Way is how a VPN reaches the internet and what it brings.
type Way struct {
	// Devs are its adapters, also while it is off. "tun*" stands for all that
	// begin so: OpenVPN takes the next free one.
	Devs []string
	// Servers are the other ends, which it reaches without itself.
	Servers []Server
	// ByUser means that it can be changed without the administrator.
	ByUser bool
}

// Server is one other end of a VPN.
type Server struct {
	Host  string `json:"host"` // a name or an address
	Port  uint16 `json:"port"`
	Proto string `json:"proto"` // "udp" or "tcp"
}

var hostRE = regexp.MustCompile(`^([A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?\.)*[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

// server checks what a file says. It becomes part of a rule of the system.
func server(host, port, proto string) (s Server, ok bool) {
	host = strings.TrimSuffix(strings.Trim(host, "[]"), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		host = ip.Unmap().WithZone("").String()
	} else if len(host) > 253 || !hostRE.MatchString(host) {
		return s, false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return s, false
	}
	s = Server{Host: host, Port: uint16(n), Proto: "udp"}
	if strings.HasPrefix(strings.ToLower(proto), "tcp") {
		s.Proto = "tcp"
	}
	return s, true
}

// Valid reports whether a file could have said this.
func (s Server) Valid() bool {
	x, ok := server(s.Host, strconv.Itoa(int(s.Port)), s.Proto)
	return ok && x == s
}

func addServer(l []Server, host, port, proto string) []Server {
	if s, ok := server(host, port, proto); ok && !slices.Contains(l, s) {
		l = append(l, s)
	}
	return l
}

// wireguardServers reads the file of a WireGuard connection.
func wireguardServers(text string) (out []Server) {
	for line := range strings.Lines(text) {
		line, _, _ = strings.Cut(line, "#")
		key, value, _ := strings.Cut(line, "=")
		if !strings.EqualFold(strings.TrimSpace(key), "endpoint") {
			continue
		}
		if host, port, err := net.SplitHostPort(strings.TrimSpace(value)); err == nil {
			out = addServer(out, host, port, "udp")
		}
	}
	return out
}

// openvpnServers reads the file of an OpenVPN connection.
func openvpnServers(text string) (out []Server) {
	port, proto := "1194", "udp"
	var remotes [][]string
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) < 2 || strings.HasPrefix(f[0], "#") || strings.HasPrefix(f[0], ";") {
			continue
		}
		for i := range f {
			f[i] = strings.Trim(f[i], `"'`)
		}
		switch f[0] {
		case "port", "rport":
			port = f[1]
		case "proto":
			proto = f[1]
		case "remote":
			remotes = append(remotes, f[1:min(len(f), 4)])
		}
	}
	for _, r := range remotes {
		p, how := port, proto
		if len(r) > 1 {
			p = r[1]
		}
		if len(r) > 2 {
			how = r[2]
		}
		out = addServer(out, r[0], p, how)
	}
	return out
}

// remoteServers reads the servers of an OpenVPN connection in NetworkManager:
// "host:port:proto, host2".
func remoteServers(remote, port string, tcp bool) (out []Server) {
	if port == "" {
		port = "1194"
	}
	for _, r := range strings.FieldsFunc(remote, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		host, p, proto := r, port, map[bool]string{true: "tcp", false: "udp"}[tcp]
		if rest, ok := strings.CutPrefix(r, "["); ok { // an IPv6 address
			host, rest, _ = strings.Cut(rest, "]")
			r = "x" + rest
		} else if ip, err := netip.ParseAddr(r); err == nil && ip.Is6() {
			r = "x"
		}
		f := strings.Split(r, ":")
		if f[0] != "x" {
			host = f[0]
		}
		if len(f) > 1 && f[1] != "" {
			p = f[1]
		}
		if len(f) > 2 && f[2] != "" {
			proto = f[2]
		}
		out = addServer(out, host, p, proto)
	}
	return out
}
