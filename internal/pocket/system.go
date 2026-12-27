package pocket

import (
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
)

// Interface is a network interface of the phone.
type Interface struct {
	Name  string   `json:"name"`
	Index int      `json:"index"`
	MTU   int      `json:"mtu"`
	Addrs []string `json:"addrs"` // with the length of the prefix
	Flags uint     `json:"flags"` // as in Go's net package
}

// System is what only the phone's own interface can tell. An app may not ask
// the kernel for it.
type System struct {
	Interfaces []Interface `json:"interfaces"`
	// Default is the interface to the internet, or empty without a connection.
	Default string   `json:"default"`
	DNS     []string `json:"dns"`
	// PrivateDNS is the server that the user has set for encrypted DNS. The
	// phone then never asks the VPN about names.
	PrivateDNS string `json:"privateDNS"`
	Hostname   string `json:"hostname"`
}

type system struct {
	mu  sync.Mutex
	now System
}

// phone is shared by the whole process, as is the phone.
var (
	phone  system
	asleep atomic.Bool
)

func awake() bool { return !asleep.Load() }

func (s *system) get() System {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now
}

// set reports whether the connection is another one than before.
func (s *system) set(n System) (moved bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := func(x System) (out []string) {
		for _, i := range x.Interfaces {
			if i.Name == x.Default {
				out = append(out, i.Addrs...)
			}
		}
		slices.Sort(out)
		return append(out, x.Default)
	}
	moved = !slices.Equal(key(s.now), key(n))
	s.now = n
	return moved
}

func (s *system) prefixes(all bool) (out []netip.Prefix) {
	n := s.get()
	for _, i := range n.Interfaces {
		for _, a := range i.Addrs {
			p, err := netip.ParsePrefix(a)
			if err != nil || p.Addr().IsLoopback() || p.Addr() == selfAddr || p.Addr() == self6 {
				continue
			}
			if all || !p.IsSingleIP() && p.Addr().IsPrivate() {
				out = append(out, netip.PrefixFrom(p.Addr().WithZone(""), p.Bits()))
			}
		}
	}
	return out
}

// local are the home and office networks that the phone is in.
func (s *system) local() []netip.Prefix {
	list := s.prefixes(false)
	for i, p := range list {
		list[i] = p.Masked()
		// The Wi-Fi says itself how large it is. It gets no more than the range
		// for private networks.
		for _, r := range private {
			if r.Contains(p.Addr()) && r.Bits() > p.Bits() {
				list[i] = r
			}
		}
	}
	return list
}

// private are the ranges of netip.Addr.IsPrivate.
var private = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("fc00::/7")}

func (s *system) servers() (out []netip.AddrPort) {
	for _, d := range s.get().DNS {
		if ip, err := netip.ParseAddr(d); err == nil && ip != dnsAddr {
			out = append(out, netip.AddrPortFrom(ip, 53))
		}
	}
	return out
}

func (s *system) hostname() string { return slug(s.get().Hostname, "phone") }

func localIPs() (out []netip.Addr) {
	for _, p := range phone.prefixes(true) {
		out = append(out, p.Addr())
	}
	return out
}

func hasIPv6() bool {
	return slices.ContainsFunc(localIPs(), func(ip netip.Addr) bool { return ip.Is6() && ip.IsGlobalUnicast() && !ip.IsPrivate() })
}
