package vpn

import (
	"encoding/base64"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"network-mesh/internal/config"
)

// Settings are what can be changed in a connection. Secrets only go in, and an
// empty one means that the old one stays. Secrets shows them on request.
type Settings struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Basic means that there is only what the file of a WireGuard connection can
	// say. The name is that of the adapter then and stays.
	Basic bool     `json:"basic,omitempty"`
	Auto  bool     `json:"auto"` // starts together with the computer
	DNS   []string `json:"dns"`

	Search []string `json:"search"` // domains for DNS; "~" is every name
	Routes []string `json:"routes"` // "10.1.0.0/16", or "10.1.0.0/16 via 10.0.0.1"
	Metric int64    `json:"metric"` // of the routes; -1 is automatic

	// WireGuard has none of these: its peers say which traffic is theirs.
	Default      bool `json:"default"`      // all traffic goes through the VPN
	IgnoreDNS    bool `json:"ignoreDNS"`    // do not take DNS servers from the VPN
	IgnoreRoutes bool `json:"ignoreRoutes"` // do not take routes from the VPN

	// These are OpenVPN's.
	Remote       string            `json:"remote"` // servers, "host:port:proto, ..."
	User         string            `json:"user"`
	Password     string            `json:"password,omitempty"`
	CertPassword string            `json:"certPassword,omitempty"`
	Options      map[string]string `json:"options"` // all others, by NetworkManager's names

	// Text are the other lines of the file, where this program itself keeps it.
	Text string `json:"text,omitempty"`

	WireGuard *WireGuard `json:"wireguard"`
}

// WireGuard is the part that only WireGuard has.
type WireGuard struct {
	Interface  string   `json:"interface"`
	Addresses  []string `json:"addresses"`
	Port       uint32   `json:"port"`       // 0 is any
	MTU        uint32   `json:"mtu"`        // 0 is automatic
	FwMark     uint32   `json:"fwmark"`     // 0 is off
	PeerRoutes bool     `json:"peerRoutes"` // the networks of the peers become routes
	PrivateKey string   `json:"privateKey,omitempty"`
	Peers      []Peer   `json:"peers"`
}

// Peer is one other side of a WireGuard connection.
type Peer struct {
	Was        string   `json:"was"` // the public key before the change
	PublicKey  string   `json:"publicKey"`
	SharedKey  string   `json:"sharedKey,omitempty"`
	Endpoint   string   `json:"endpoint"`
	AllowedIPs []string `json:"allowedIPs"`
	KeepAlive  uint32   `json:"keepAlive"`
}

// Keys are the secrets of a WireGuard connection.
type Keys struct {
	Private string            `json:"private"`
	Public  string            `json:"public"` // the one that the other side needs
	Shared  map[string]string `json:"shared"` // by the peer's public key
}

// ZTNetwork is a network that ZeroTier has joined.
type ZTNetwork struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Status    string   `json:"status"`
	Addresses []string `json:"assignedAddresses"`
	Managed   bool     `json:"allowManaged"`
	Global    bool     `json:"allowGlobal"`
	Default   bool     `json:"allowDefault"`
	DNS       bool     `json:"allowDNS"`
}

// TrialSeconds is how long new settings of a running connection wait for the
// user's word before the old ones come back.
const TrialSeconds = 60

func bad(what, value string) error {
	return &config.Error{Code: "vpn_" + what, Detail: value}
}

func checkKey(k string) error {
	if b, err := base64.StdEncoding.DecodeString(k); err != nil || len(b) != 32 {
		return bad("key", "")
	}
	return nil
}

func checkEndpoint(s string) error {
	host, port, err := net.SplitHostPort(s)
	if n, perr := strconv.ParseUint(port, 10, 16); err != nil || perr != nil || n == 0 || host == "" || strings.ContainsAny(host, "/#;,[]=") || strings.ContainsFunc(host, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return bad("endpoint", s)
	}
	return nil
}

var (
	optionRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	domainRE    = regexp.MustCompile(`^~?[\pL\pN_.-]*$`)
	interfaceRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,14}$`) // the kernel allows 15
)

// prefix reads an address with or without the size of its network.
func prefix(s string) (netip.Prefix, error) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p, nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil || a.Zone() != "" {
		return netip.Prefix{}, bad("address", s)
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// check finds what NetworkManager would refuse with words nobody understands.
func (s Settings) check() error {
	if strings.TrimSpace(s.Name) == "" {
		return bad("name", "")
	}
	for _, d := range s.DNS {
		// A zone may hold anything, also the end of a line.
		if a, err := netip.ParseAddr(d); err != nil || a.Zone() != "" {
			return bad("address", d)
		}
	}
	for _, d := range s.Search {
		if !domainRE.MatchString(d) {
			return bad("option", d)
		}
	}
	for _, r := range s.Routes {
		dest, via, ok := strings.Cut(r, " via ")
		if _, err := prefix(dest); err != nil {
			return err
		}
		if _, err := netip.ParseAddr(via); ok && err != nil {
			return bad("address", via)
		}
	}
	for k, v := range s.Options {
		if !optionRE.MatchString(k) || strings.ContainsAny(v, "\r\n") {
			return bad("option", k)
		}
	}
	w := s.WireGuard
	if w == nil {
		return nil
	}
	if !s.Basic && !interfaceRE.MatchString(w.Interface) {
		return bad("interface", w.Interface)
	}
	for _, a := range w.Addresses {
		if _, err := prefix(a); err != nil {
			return err
		}
	}
	if w.PrivateKey != "" && checkKey(w.PrivateKey) != nil {
		return checkKey(w.PrivateKey)
	}
	seen := map[string]bool{}
	for _, p := range w.Peers {
		if err := checkKey(p.PublicKey); err != nil {
			return err
		}
		if seen[p.PublicKey] {
			return bad("twice", "")
		}
		seen[p.PublicKey] = true
		if p.SharedKey != "" && checkKey(p.SharedKey) != nil {
			return checkKey(p.SharedKey)
		}
		if p.Endpoint != "" {
			if err := checkEndpoint(p.Endpoint); err != nil {
				return err
			}
		}
		for _, a := range p.AllowedIPs {
			if _, err := prefix(a); err != nil {
				return err
			}
		}
	}
	return nil
}
