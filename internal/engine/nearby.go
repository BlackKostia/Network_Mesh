package engine

import (
	"cmp"
	"context"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"network-mesh/internal/config"
)

// Nearby is a device that the computer has talked to in one of its own
// networks, such as Wi-Fi.
type Nearby struct {
	Net     string `json:"net"`
	IP      string `json:"ip"`
	Name    string `json:"name,omitempty"`
	Gateway bool   `json:"gateway,omitempty"`
}

type neighbor struct {
	iface string
	ip    netip.Addr
}

type nearby struct {
	mu    sync.Mutex
	at    time.Time
	seen  []neighbor
	gates []netip.Addr
	names map[string]string // by address; empty while it is not known
}

// list returns what was seen, and looks up new names for the next time.
func (n *nearby) list() []Nearby {
	n.mu.Lock()
	defer n.mu.Unlock()
	if time.Since(n.at) > neighborsFor {
		n.at = time.Now()
		n.seen, n.gates = neighbors()
	}
	if n.names == nil {
		n.names = map[string]string{}
	}
	out := []Nearby{}
	var ask []string
	for _, x := range n.seen {
		if !physical(x.iface, tunnel) || !x.ip.Is4() || x.ip.IsMulticast() || x.ip.IsLinkLocalUnicast() || x.ip.As4()[3] == 255 {
			continue
		}
		ip := x.ip.String()
		name, known := n.names[ip]
		if !known && len(ask) < 32 {
			n.names[ip] = ""
			ask = append(ask, ip)
		}
		out = append(out, Nearby{config.SystemPrefix + x.iface, ip, name, slices.Contains(n.gates, x.ip)})
	}
	slices.SortFunc(out, func(a, b Nearby) int {
		return cmp.Or(cmp.Compare(a.Net, b.Net), netip.MustParseAddr(a.IP).Compare(netip.MustParseAddr(b.IP)))
	})
	out = slices.Compact(out)
	if len(ask) > 0 {
		go n.name(ask)
	}
	return out
}

func (n *nearby) name(ips []string) {
	for _, ip := range ips {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		names, _ := net.DefaultResolver.LookupAddr(ctx, ip)
		cancel()
		if len(names) == 0 {
			continue
		}
		n.mu.Lock()
		n.names[ip] = strings.TrimSuffix(names[0], ".")
		n.mu.Unlock()
	}
}

// LookNearby sends an empty packet to every address of the computer's own small
// networks. The system then has to ask who is there, and remembers the answers.
func (m *Manager) LookNearby(ctx context.Context) {
	for _, a := range systemAddrs() {
		if !a.prefix.Addr().Is4() || !a.prefix.Addr().IsPrivate() || a.prefix.Bits() < 22 || a.prefix.Bits() > 30 || !physical(a.iface, tunnel) {
			continue
		}
		pc, err := net.ListenPacket("udp4", netip.AddrPortFrom(a.prefix.Addr(), 0).String())
		if err != nil {
			continue
		}
		for ip := a.prefix.Masked().Addr().Next(); a.prefix.Contains(ip); ip = ip.Next() {
			pc.WriteTo(nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, 9)))
			if ip.As4()[3]%32 == 0 {
				time.Sleep(20 * time.Millisecond) // the system keeps few questions at once
			}
		}
		pc.Close()
	}
	select {
	case <-ctx.Done():
	case <-time.After(1500 * time.Millisecond):
	}
	m.nearby.mu.Lock()
	m.nearby.at = time.Time{}
	m.nearby.mu.Unlock()
}
