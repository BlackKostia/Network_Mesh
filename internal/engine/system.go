package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"

	"network-mesh/internal/config"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/router"
)

// SystemNet is a network that this computer is connected to outside this app,
// such as Ethernet, Wi-Fi, another VPN or Docker.
type SystemNet struct {
	ID      string   `json:"id"` // what a bridge stores
	Name    string   `json:"name"`
	Kind    string   `json:"kind,omitempty"` // if the name does not show it
	IPs     []string `json:"ips"`
	Subnets []string `json:"subnets"`
	MAC     string   `json:"mac,omitempty"` // of this computer in a cable or Wi-Fi network
	// In and Out are the speed now in bytes per second, zero if it is small.
	In  int64 `json:"in"`
	Out int64 `json:"out"`
	// Internet means that the system sends the internet's traffic there.
	Internet bool `json:"internet"`
	// Official is there if Tailscale's own program made this network.
	Official *Official `json:"official,omitempty"`
}

type sysAddr struct {
	iface  string
	prefix netip.Prefix // the address with its mask
}

// systemAddrs lists the usable addresses of interfaces that are up.
func systemAddrs() []sysAddr {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []sysAddr
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || netsetup.Ours(i.Name) {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err == nil && !p.Addr().IsLinkLocalUnicast() {
				out = append(out, sysAddr{i.Name, p})
			}
		}
	}
	// IPv4 first: it is what people know their networks by.
	slices.SortStableFunc(out, func(a, b sysAddr) int {
		return cmp.Compare(a.prefix.Addr().BitLen(), b.prefix.Addr().BitLen())
	})
	return out
}

func systemNets() []SystemNet {
	nets := []SystemNet{}
	addrs := systemAddrs()
	// Connecting a UDP socket sends nothing, see reaches.
	var out netip.Addr
	if c, err := net.Dial("udp4", "1.1.1.1:9"); err == nil {
		out = addrOf(c.LocalAddr()).Addr()
		c.Close()
	}
	for _, a := range addrs {
		id := config.SystemPrefix + a.iface
		i := slices.IndexFunc(nets, func(n SystemNet) bool { return n.ID == id })
		if i < 0 {
			i = len(nets)
			nets = append(nets, SystemNet{ID: id, Name: a.iface, Kind: netsetup.Kind(a.iface), Subnets: []string{}, MAC: ownMAC(a.iface)})
		}
		nets[i].Internet = nets[i].Internet || a.prefix.Addr() == out
		nets[i].IPs = append(nets[i].IPs, a.prefix.Addr().String())
		if a.prefix.Bits() < a.prefix.Addr().BitLen() {
			nets[i].Subnets = append(nets[i].Subnets, a.prefix.Masked().String())
		}
	}
	slices.SortFunc(nets, func(a, b SystemNet) int { return cmp.Compare(a.Name, b.Name) })
	return nets
}

func ownMAC(iface string) string {
	i, err := net.InterfaceByName(iface)
	if err != nil || !physical(iface, tunnel) {
		return ""
	}
	return router.MAC(i.HardwareAddr.String())
}

// system is the side of a bridge that is not a Tailscale network of this app.
type system struct {
	iface     string // empty means whatever the system's routing table picks
	proxyPort uint16 // our own proxy, which a bridge must not expose
}

func systemSide(id string, proxyPort uint16) (system, bool) {
	name, ok := config.SystemInterface(id)
	return system{name, proxyPort}, ok
}

// listenIPs returns the addresses to listen on. None means that the interface
// is down or gone.
func (s system) listenIPs() []netip.Addr {
	var out []netip.Addr
	for _, a := range systemAddrs() {
		if s.iface == "" || s.iface == a.iface {
			out = append(out, a.prefix.Addr())
		}
	}
	if s.iface == "" {
		out = append(out, netip.MustParseAddr("127.0.0.1"))
	}
	return out
}

func (s system) ready() bool { return len(s.listenIPs()) > 0 }

// reaches reports whether the system would send packets for ip through this
// interface. Connecting a UDP socket sends nothing, but makes the system pick
// a route and with it a source address.
func (s system) reaches(ip netip.Addr) bool {
	if name, ok := netsetup.WayTo(ip); ok {
		return name != "" && (s.iface == "" || s.iface == name)
	}
	c, err := net.Dial("udp", netip.AddrPortFrom(ip, 9).String())
	if err != nil {
		return false
	}
	defer c.Close()
	if s.iface == "" {
		return true
	}
	src := c.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap().WithZone("")
	return slices.ContainsFunc(systemAddrs(), func(a sysAddr) bool {
		return a.iface == s.iface && a.prefix.Addr() == src
	})
}

func isOwnAddr(ip netip.Addr) bool {
	return ip.IsLoopback() || ip.IsUnspecified() ||
		slices.ContainsFunc(systemAddrs(), func(a sysAddr) bool { return a.prefix.Addr() == ip })
}

func (s system) dial(ctx context.Context, network, host string, port uint16) (net.Conn, error) {
	host = normalizeHost(host)
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else if ips, err = net.DefaultResolver.LookupNetIP(ctx, "ip", host); err != nil {
		return nil, err
	}
	err := fmt.Errorf("%s: %w", host, ErrNotInNetwork)
	for _, ip := range ips {
		ip = ip.Unmap()
		if !s.reaches(ip) {
			continue
		}
		if port == s.proxyPort && isOwnAddr(ip) {
			return nil, errors.New("the app's own proxy cannot be opened through a bridge")
		}
		var d net.Dialer
		c, derr := d.DialContext(ctx, network, netip.AddrPortFrom(ip, port).String())
		if derr == nil {
			return c, nil
		}
		err = derr
	}
	return nil, err
}

// listen opens a port on this side of a port bridge.
func (s system) listen(ctx context.Context, l *link, proto string, port uint16, dial dialFunc) error {
	ips := s.listenIPs()
	if s.iface == "" && proto == "tcp" {
		ips = []netip.Addr{netip.IPv6Unspecified()} // IPv4 too, and future addresses
		if ln, err := net.Listen("tcp6", "[::1]:0"); err != nil {
			ips = []netip.Addr{netip.IPv4Unspecified()}
		} else {
			ln.Close()
		}
	}
	// UDP needs one socket for each address, or replies could leave with an
	// address that the client did not write to.
	opened := 0
	var firstErr error
	for _, ip := range ips {
		lc, network, addr := bind(proto, ip, port)
		var err error
		if proto == "tcp" {
			var ln net.Listener
			if ln, err = lc.Listen(ctx, network, addr); err == nil {
				l.own(ln)
				go serveTCP(ctx, ln, dial, l.cnt)
			}
		} else {
			var pc net.PacketConn
			if pc, err = lc.ListenPacket(ctx, network, addr); err == nil {
				l.own(pc)
				go serveUDP(ctx, pc, dial, l.cnt)
			}
		}
		if err == nil {
			opened++
		} else {
			firstErr = cmp.Or(firstErr, err)
			// A new IPv6 address cannot be used until the system has checked
			// that it is unique, which must not break IPv4.
			if ip.Is4() {
				break
			}
		}
	}
	if firstErr != nil && (opened == 0 || ips[0].Is4() && opened < countIPv4(ips)) {
		return firstErr
	}
	return nil
}

func countIPv4(ips []netip.Addr) (n int) {
	for _, ip := range ips {
		if ip.Is4() {
			n++
		}
	}
	return n
}
