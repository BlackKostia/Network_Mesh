package engine

import (
	"net"
	"net/netip"
	"regexp"

	"network-mesh/internal/config"
	"network-mesh/internal/router"
)

// likeCable are the adapters of ZeroTier, whose networks have hardware
// addresses as a cable network does. OpenVPN's driver for Windows also shows
// some, but it makes them up itself.
var likeCable = regexp.MustCompile(`(?i)^(zt|feth|zerotier)`)

// virtual returns the hardware addresses in ZeroTier networks, by the network
// and the address in it.
func (n *nearby) virtual() map[string]string {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := map[string]string{}
	for _, x := range n.seen {
		if !likeCable.MatchString(x.iface) || !x.ip.Is4() || x.ip.IsMulticast() {
			continue
		}
		if mac := router.MAC(net.HardwareAddr(x.mac[:]).String()); mac != "" {
			out[config.SystemPrefix+x.iface+" "+x.ip.String()] = mac
		}
	}
	return out
}

// lanAddr takes the address at which a device is reached, if that can be one in
// a home network.
func lanAddr(endpoint string) netip.Addr {
	a, err := netip.ParseAddrPort(endpoint)
	if ip := a.Addr().Unmap(); err == nil && ip.Is4() && ip.IsPrivate() {
		return ip
	}
	return netip.Addr{}
}

// hardwareLocked adds the devices of VPNs that are in the same Wi-Fi or cable
// network as this computer. The VPN does not tell their hardware addresses, but
// the computer sees them there. They are remembered: a quiet device soon has no
// direct way, and its network card stays the same.
func (m *Manager) hardwareLocked(out map[string]string, s *State) map[string]string {
	here := map[string]string{}
	for _, d := range s.Nearby {
		if d.Last != 0 || d.Virtual {
			continue
		}
		// Behind the router there can be others. The same address in two
		// networks says nothing.
		if _, twice := here[d.IP]; twice || d.Gateway {
			d.MAC = ""
		}
		here[d.IP] = d.MAC
	}
	if m.cards == nil {
		m.cards = map[string]string{}
	}
	add := func(peers []Peer) {
		for _, p := range peers {
			if p.at.IsValid() && here[p.at.String()] != "" {
				m.cards[p.ID] = here[p.at.String()]
			}
			if mac := m.cards[p.ID]; mac != "" {
				out[p.ID] = mac
			}
		}
	}
	for _, p := range s.Profiles {
		add(p.Peers)
	}
	for _, n := range s.System {
		if n.Official != nil {
			add(n.Official.Peers)
		}
	}
	return out
}
