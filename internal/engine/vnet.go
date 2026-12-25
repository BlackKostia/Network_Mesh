package engine

import (
	"cmp"
	"context"
	"fmt"
	"net"
	"net/netip"
	"slices"

	"tailscale-many/internal/config"
	"tailscale-many/internal/netsetup"
)

// lowPortBase plus a low port is where the app listens for it. The firewall
// redirects the low port there.
const lowPortBase = 42000

// vroute is one destination on the virtual adapter: a bridge from a network
// of this computer to a whole device or a subnet.
type vroute struct {
	dst    netip.Prefix
	from   system
	dial   func(ctx context.Context, network string, dst netip.AddrPort) (net.Conn, error)
	ping   func(ctx context.Context) error // nil if ping is not supported
	cnt    *counters
	ctx    context.Context
	bridge string
}

// allows reports whether a packet's sender may use the route: programs on this
// computer, and devices of the network that the bridge opens to.
func (r *vroute) allows(src, self netip.Addr) bool {
	return src == self || slices.ContainsFunc(systemAddrs(), func(a sysAddr) bool {
		return (r.from.iface == "" && a.prefix.Addr() == src) || (r.from.iface == a.iface && a.prefix.Contains(src))
	})
}

// virtualNets are candidates for the adapter's network.
var virtualNets = []string{"10.213.77.0/24", "172.31.213.0/24", "192.168.213.0/24", "10.99.213.0/24"}

// assignVirtual gives every whole-device bridge from the system an address on
// the adapter. Addresses stay the same for as long as the bridge exists.
func assignVirtual(c *config.Config) error {
	needed := func(b config.Bridge) bool {
		_, ok := config.SystemInterface(b.From)
		return ok && b.Kind != config.BridgePort
	}
	if !slices.ContainsFunc(c.Bridges, needed) {
		return nil
	}
	if !netsetup.Supported() {
		return &config.Error{Code: "bridge_system_port_only"}
	}
	busy := func(p netip.Prefix) bool {
		return slices.ContainsFunc(systemAddrs(), func(a sysAddr) bool {
			return a.iface != netsetup.Device && a.prefix.Overlaps(p)
		})
	}
	if c.Settings.VirtualNet == "" {
		for _, s := range virtualNets {
			if !busy(netip.MustParsePrefix(s)) {
				c.Settings.VirtualNet = s
				break
			}
		}
	}
	vnet, err := netip.ParsePrefix(c.Settings.VirtualNet)
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for i := range c.Bridges {
		b := &c.Bridges[i]
		if !needed(*b) || b.Kind != config.BridgeDevice {
			b.VirtualIP = ""
			continue
		}
		if ip, err := netip.ParseAddr(b.VirtualIP); err != nil || !vnet.Contains(ip) || used[b.VirtualIP] {
			b.VirtualIP = ""
		}
		used[b.VirtualIP] = true
	}
	for i := range c.Bridges {
		b := &c.Bridges[i]
		if needed(*b) && b.Kind == config.BridgeSubnet && b.Enabled {
			for _, s := range b.Subnets {
				// The computer already reaches this subnet some other way.
				if p := netip.MustParsePrefix(s); busy(p) || p.Overlaps(vnet) {
					return &config.Error{Code: "subnet_is_local", Detail: s}
				}
			}
		}
		if !needed(*b) || b.Kind != config.BridgeDevice || b.VirtualIP != "" {
			continue
		}
		ip := vnet.Addr().Next().Next() // the first one is the adapter itself
		for used[ip.String()] {
			ip = ip.Next()
		}
		if !vnet.Contains(ip.Next()) {
			return &config.Error{Code: "too_many"}
		}
		b.VirtualIP = ip.String()
		used[b.VirtualIP] = true
	}
	return nil
}

// Plan says what the configuration needs from the administrator. Turning a
// bridge off keeps its harmless parts, so that turning it on again does not
// ask for the password.
func Plan(c config.Config) netsetup.Plan {
	p := netsetup.Plan{Routes: []string{}, Forward: []string{}, Ports: []netsetup.Port{}}
	if !netsetup.Supported() {
		return p
	}
	for _, b := range c.Bridges {
		iface, ok := config.SystemInterface(b.From)
		if !ok {
			continue
		}
		if b.Kind == config.BridgePort {
			if netsetup.NeedsRedirect(b.ListenPort) {
				p.Ports = append(p.Ports, redirect(b))
			}
			continue
		}
		if b.Kind == config.BridgeSubnet && !b.Enabled {
			continue
		}
		vnet, err := netip.ParsePrefix(c.Settings.VirtualNet)
		if err != nil {
			continue
		}
		p.Addr = netip.PrefixFrom(vnet.Addr().Next(), vnet.Bits()).String()
		p.Routes = append(p.Routes, b.Subnets...)
		if iface != "" {
			p.Forward = append(p.Forward, iface)
		}
	}
	slices.Sort(p.Routes)
	p.Routes = slices.Compact(p.Routes)
	slices.Sort(p.Forward)
	p.Forward = slices.Compact(p.Forward)
	slices.SortFunc(p.Ports, func(a, b netsetup.Port) int {
		return cmp.Or(cmp.Compare(a.Port, b.Port), cmp.Compare(a.Proto, b.Proto), cmp.Compare(a.Iface, b.Iface))
	})
	return p
}

func redirect(b config.Bridge) netsetup.Port {
	iface, _ := config.SystemInterface(b.From)
	return netsetup.Port{Iface: iface, Proto: b.Proto, Port: b.ListenPort, To: lowPortBase + b.ListenPort}
}

// permitted reports whether the administrator has already set up what bridge b
// needs.
func permitted(b config.Bridge, c config.Config, have netsetup.Plan) bool {
	c.Bridges = []config.Bridge{b}
	want := Plan(c)
	covers := func(have, want []string) bool {
		return !slices.ContainsFunc(want, func(s string) bool { return !slices.Contains(have, s) })
	}
	return (want.Addr == "" || want.Addr == have.Addr) && covers(have.Routes, want.Routes) && covers(have.Forward, want.Forward) &&
		!slices.ContainsFunc(want.Ports, func(p netsetup.Port) bool { return !slices.Contains(have.Ports, p) })
}

// startVirtual adds a bridge from the system to a whole device or a subnet.
func (m *Manager) startVirtual(ctx context.Context, l *link, b config.Bridge, from system, to dialer) error {
	a, err := m.adapterLocked()
	if err != nil {
		return err
	}
	add := func(dst netip.Prefix, r vroute) {
		r.dst, r.from, r.cnt, r.ctx, r.bridge = dst, from, l.cnt, ctx, b.ID
		a.add(&r)
	}
	l.closers = append(l.closers, func() { a.remove(b.ID) })
	if b.Kind == config.BridgeDevice {
		ip, err := netip.ParseAddr(b.VirtualIP)
		if err != nil {
			return err
		}
		r := vroute{dial: func(ctx context.Context, network string, dst netip.AddrPort) (net.Conn, error) {
			return to.dial(ctx, network, b.TargetHost, dst.Port())
		}}
		if c, ok := to.(*conn); ok {
			r.ping = func(ctx context.Context) error {
				ip, err := c.resolve(ctx, b.TargetHost)
				if err != nil {
					return err
				}
				res, err := c.ping(ctx, ip)
				if err == nil && res.Err != "" {
					err = fmt.Errorf("%s", res.Err)
				}
				return err
			}
		}
		add(netip.PrefixFrom(ip, 32), r)
		return nil
	}
	for _, s := range b.Subnets {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return err
		}
		add(p, vroute{dial: func(ctx context.Context, network string, dst netip.AddrPort) (net.Conn, error) {
			return to.dial(ctx, network, dst.Addr().String(), dst.Port())
		}})
	}
	return nil
}
