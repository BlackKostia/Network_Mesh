package router

import (
	"context"
	"encoding/base64"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Members are the devices at home that use a VPN. Without any, all do.
type Members []string

func (m Members) ok() bool {
	return len(m) < 200 && !slices.ContainsFunc(m, func(x string) bool { return x == "" || MAC(x) != x })
}

// VPNState is a VPN that the router itself is connected to.
type VPNState struct {
	Devices Members
	// Seen is when the VPN server last answered, zero if it never has.
	Seen time.Time
}

// Tunnel is a Router that can connect to a WireGuard VPN by itself and send
// devices at home through it. Without the VPN these have no internet.
type Tunnel interface {
	Router
	// Connect makes w the only such VPN. Unless KeepVPN follows in time, the
	// router goes back to how it was.
	Connect(ctx context.Context, w *WireGuard, m Members, trial time.Duration) error
	// Members changes who uses the VPN.
	Members(ctx context.Context, m Members) error
	KeepVPN(ctx context.Context) error
	// VPN returns nil if there is none.
	VPN(ctx context.Context) (*VPNState, error)
	Disconnect(ctx context.Context) error
}

// WireGuard is what a router needs of the file of a VPN service.
type WireGuard struct {
	Key       string
	Addresses []netip.Prefix // IPv4 only
	DNS       netip.Addr
	MTU       int
	Peer      WireGuardPeer
}

type WireGuardPeer struct {
	Key, Shared, Host string
	Port              uint16
}

var (
	errVPNFile = &Error{Code: "rt_vpn_file"} // not a file of WireGuard
	errVPNPart = &Error{Code: "rt_vpn_part"} // does not lead to the internet
	hostName   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
)

func wgKey(s string) bool {
	b, err := base64.StdEncoding.Strict().DecodeString(s)
	return err == nil && len(b) == 32
}

// ParseWireGuard reads a file of WireGuard. Commands in it, such as PostUp, are
// left out.
func ParseWireGuard(text string) (*WireGuard, error) {
	w := &WireGuard{}
	var peers []WireGuardPeer
	var internet []bool
	section := ""
	for line := range strings.Lines(strings.TrimPrefix(text, "\ufeff")) {
		line, _, _ = strings.Cut(line, "#")
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = strings.ToLower(line)
			if section == "[peer]" {
				peers, internet = append(peers, WireGuardPeer{}), append(internet, false)
			}
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		name, value = strings.ToLower(strings.TrimSpace(name)), strings.TrimSpace(value)
		if !ok {
			return nil, errVPNFile
		}
		list := func(yield func(string) bool) {
			for x := range strings.SplitSeq(value, ",") {
				if !yield(strings.TrimSpace(x)) {
					return
				}
			}
		}
		if section == "[interface]" {
			switch name {
			case "privatekey":
				w.Key = value
			case "mtu":
				w.MTU, _ = strconv.Atoi(value)
			case "address":
				for x := range list {
					if !strings.Contains(x, "/") {
						x += "/32"
					}
					if p, err := netip.ParsePrefix(x); err == nil && p.Addr().Is4() {
						w.Addresses = append(w.Addresses, p)
					}
				}
			case "dns":
				for x := range list {
					if a, err := netip.ParseAddr(x); err == nil && a.Is4() && !w.DNS.IsValid() {
						w.DNS = a
					}
				}
			}
		} else if section == "[peer]" {
			p := &peers[len(peers)-1]
			switch name {
			case "publickey":
				p.Key = value
			case "presharedkey":
				p.Shared = value
			case "allowedips":
				var halves int
				for x := range list {
					switch x {
					case "0.0.0.0/0":
						internet[len(peers)-1] = true
					case "0.0.0.0/1", "128.0.0.0/1":
						halves++
					}
				}
				if halves == 2 {
					internet[len(peers)-1] = true
				}
			case "endpoint":
				host, port, err := net.SplitHostPort(value)
				n, err2 := strconv.ParseUint(port, 10, 16)
				if err != nil || err2 != nil {
					return nil, errVPNFile
				}
				p.Host, p.Port = host, uint16(n)
			}
		}
	}
	if w.Key == "" || len(peers) == 0 {
		return nil, errVPNFile
	}
	i := slices.Index(internet, true)
	if i < 0 {
		return nil, errVPNPart
	}
	if w.Peer = peers[i]; !w.DNS.IsValid() {
		w.DNS = publicDNS
	}
	if !w.ok() {
		return nil, errVPNFile
	}
	return w, nil
}

// publicDNS answers if the VPN has no name server of its own.
var publicDNS = netip.MustParseAddr("9.9.9.9")

func (w *WireGuard) ok() bool {
	a, err := netip.ParseAddr(w.Peer.Host)
	if a.Zone() != "" { // may have any characters
		return false
	}
	return wgKey(w.Key) && wgKey(w.Peer.Key) && (w.Peer.Shared == "" || wgKey(w.Peer.Shared)) && w.Peer.Port != 0 &&
		(err == nil || hostName.MatchString(w.Peer.Host)) && len(w.Addresses) > 0 && w.DNS.Is4() && (w.MTU == 0 || w.MTU >= 1280 && w.MTU <= 1500)
}
