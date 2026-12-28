package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"

	"network-mesh/internal/config"
	"network-mesh/internal/netsetup"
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
	ping   func(ctx context.Context, dst netip.Addr) error          // nil if ping is not supported
	dns    func(ctx context.Context, query []byte, tcp bool) []byte // answers instead of dial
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

// dnsAddr is where the app answers questions about names.
func dnsAddr(vnet netip.Prefix) netip.Addr {
	b := vnet.Masked().Addr().As4()
	b[3] = 254
	return netip.AddrFrom4(b)
}

// taken reports how much of p the computer already reaches another way: the
// length of the most specific route that overlaps it, or 0.
func taken(p netip.Prefix) (bits int) {
	for _, a := range systemAddrs() {
		if a.prefix.Overlaps(p) {
			bits = max(bits, a.prefix.Bits())
		}
	}
	for _, r := range netsetup.Routes() {
		if !netsetup.Ours(r.Iface) && r.Dst.Overlaps(p) {
			bits = max(bits, r.Dst.Bits())
		}
	}
	return bits
}

// broad routes send most of the internet into a VPN. A more specific route
// beside one takes nothing from anybody.
const broad = 8

// freeNet returns the first network that nobody uses.
func freeNet(from []string) (string, error) {
	for _, s := range from {
		if taken(netip.MustParsePrefix(s)) < broad {
			return s, nil
		}
	}
	return "", &config.Error{Code: "no_free_net"}
}

// assignVirtual chooses the adapter's networks and gives every whole-device
// bridge from the system an address there. Addresses stay the same for as long
// as the bridge exists. Only what differs from old is checked, because a VPN
// that came later must not get in the way of other changes.
func assignVirtual(c *config.Config, old config.Config) (err error) {
	if c.Settings.AllApps && !old.Settings.AllApps {
		if !netsetup.Supported() {
			return &config.Error{Code: "all_apps_unsupported"}
		}
		if c.Settings.PoolNet == "" || taken(netip.MustParsePrefix(c.Settings.PoolNet)) >= broad {
			if c.Settings.PoolNet, err = freeNet(poolNets); err != nil {
				return err
			}
		}
	}
	needed := func(b config.Bridge) bool {
		_, ok := config.SystemInterface(b.From)
		return ok && b.Kind != config.BridgePort
	}
	if !netsetup.CanForward {
		for _, b := range c.Bridges {
			if needed(b) && b.Enabled && b.From != config.SystemAny && !slices.ContainsFunc(old.Bridges, func(o config.Bridge) bool {
				return o.ID == b.ID && o.Enabled && o.From == b.From && o.Kind == b.Kind
			}) {
				return &config.Error{Code: "bridge_only_this"}
			}
		}
	}
	bridged := slices.ContainsFunc(c.Bridges, needed)
	if !bridged && c.Settings.PoolNet == "" {
		return nil
	}
	if !netsetup.Supported() {
		return &config.Error{Code: "bridge_system_port_only"}
	}
	if c.Settings.VirtualNet == "" {
		if c.Settings.VirtualNet, err = freeNet(virtualNets); err != nil {
			return err
		}
	}
	vnet, err := netip.ParsePrefix(c.Settings.VirtualNet)
	if err != nil {
		return err
	}
	used := map[string]bool{dnsAddr(vnet).String(): true}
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
				if slices.ContainsFunc(old.Bridges, func(o config.Bridge) bool {
					return o.ID == b.ID && o.Enabled && o.From == b.From && slices.Contains(o.Subnets, s)
				}) {
					continue
				}
				// The computer already reaches this subnet some other way.
				if p := netip.MustParsePrefix(s); taken(p) >= broad || p.Overlaps(vnet) || overlaps(p, c.Settings.PoolNet) {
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

// configID names the configuration in a folder, without telling where it is.
func configID(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil { // also without short names
		dir = real
	}
	sum := sha256.Sum256([]byte(strings.ToLower(dir)))
	return hex.EncodeToString(sum[:8])
}

// Plan says what the configuration needs from the administrator. Turning a
// bridge off keeps its harmless parts, so that turning it on again does not
// ask for the password.
func Plan(dir string, c config.Config) netsetup.Plan {
	p := netsetup.Plan{Routes: []string{}, Forward: []string{}, Ports: []netsetup.Port{}}
	if !netsetup.Supported() {
		return p
	}
	if vnet, err := netip.ParsePrefix(c.Settings.VirtualNet); err == nil && c.Settings.PoolNet != "" {
		p.Addr = netip.PrefixFrom(vnet.Addr().Next(), vnet.Bits()).String()
		p.Routes = append(p.Routes, c.Settings.PoolNet)
		p.DNS, p.Domains, p.Short = dnsAddr(vnet).String(), domains(c), AliasZone
	}
	if p.Programs = steeredPrograms(c); len(p.Programs) > 0 {
		p.Owner = configID(dir)
	}
	if p.Home = homeNet(c); p.Home != nil {
		p.Owner = configID(dir)
	}
	for _, b := range c.Bridges {
		iface, ok := config.SystemInterface(b.From)
		if !ok {
			continue
		}
		if b.Kind == config.BridgePort {
			for _, x := range b.Ports() {
				if netsetup.NeedsRedirect(x.Listen) {
					p.Ports = append(p.Ports, redirect(b, x.Listen))
				}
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

func overlaps(p netip.Prefix, other string) bool {
	o, err := netip.ParsePrefix(other)
	return err == nil && o.Overlaps(p)
}

func redirect(b config.Bridge, port uint16) netsetup.Port {
	iface, _ := config.SystemInterface(b.From)
	return netsetup.Port{Iface: iface, Proto: b.Proto, Port: port, To: lowPortBase + port}
}

// permitted reports whether the administrator has already set up what bridge b
// needs.
func permitted(b config.Bridge, c config.Config, have netsetup.Plan) bool {
	c.Bridges, c.Settings.PoolNet, c.Programs = []config.Bridge{b}, "", nil
	want := Plan("", c) // without programs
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
			r.ping = func(ctx context.Context, _ netip.Addr) error {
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
