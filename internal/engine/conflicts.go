package engine

import (
	"cmp"
	"net"
	"net/netip"
	"regexp"
	"runtime"
	"slices"

	"network-mesh/internal/config"
	"network-mesh/internal/netsetup"
)

// Conflict is an address range that two networks claim, so that a program can
// reach only one of them by its plain address.
type Conflict struct {
	ID string `json:"id"` // the same as long as the conflict is
	// Kind is system (both belong to the computer), mixed (one of them does),
	// own (neither does) or default (both want the whole internet).
	Kind string `json:"kind"`
	Net  string `json:"net"`
	// A gets the connections now, and B does not.
	A Claim `json:"a"`
	B Claim `json:"b"`
	// Ignored means that the user does not want to hear about it.
	Ignored bool `json:"ignored"`
}

// Claim is one side of a conflict.
type Claim struct {
	Side string `json:"side"` // a profile ID or a system network
	Net  string `json:"net"`
	// Routes are the other networks that an adapter of the computer leads to.
	// They have to stay when the conflict is solved.
	Routes []string `json:"routes,omitempty"`
}

// A range that is broader than this is a way to the internet, and one that is
// narrower was put there for a single device, often to solve a conflict.
const minClaim, maxClaim = 8, 30

func claims(p netip.Prefix) bool {
	return p.Addr().Is4() && p.Bits() >= minClaim && p.Bits() <= maxClaim &&
		!p.Addr().IsLinkLocalUnicast() && !p.Addr().IsMulticast() && !p.Addr().IsLoopback()
}

func sysRoutes() []netsetup.SysRoute {
	routes := netsetup.Routes()
	if routes == nil {
		for _, a := range systemAddrs() {
			routes = append(routes, netsetup.SysRoute{Iface: a.iface, Dst: a.prefix.Masked()})
		}
	}
	for _, name := range netsetup.Defaults() {
		routes = append(routes, netsetup.SysRoute{Iface: name, Dst: netip.PrefixFrom(netip.IPv4Unspecified(), 0)})
	}
	return slices.DeleteFunc(routes, func(r netsetup.SysRoute) bool { return netsetup.Ours(r.Iface) })
}

func tunnel(name string) bool {
	i, err := net.InterfaceByName(name)
	if err != nil || i.Flags&net.FlagPointToPoint != 0 {
		return err == nil
	}
	if runtime.GOOS != "windows" {
		return false
	}
	// Windows calls WireGuard and OpenVPN ordinary adapters.
	return slices.ContainsFunc(netsetup.Counters([]string{name}), func(c netsetup.Counter) bool { return c.Tunnel })
}

// physical reports whether an adapter is a cable or Wi-Fi, going by its name.
func physical(name string, tunnel func(string) bool) bool {
	return !tunnel(name) && !virtualName.MatchString(name)
}

var virtualName = regexp.MustCompile(`(?i)^(zt|feth|vmenet|bridge1\d\d$|zerotier|wg|wireguard|tun|tap|tailscale|openvpn|wt\d|docker|br-|virbr|vmnet|vmware|vbox|virtualbox|vethernet|podman|cni|flannel|lxc|incus)`)

// findConflicts compares the routes of the computer with those of our networks.
// winner says which adapter the system uses for an address.
func findConflicts(routes []netsetup.SysRoute, own []Claim, tunnel func(string) bool, winner func(netip.Addr) string) []Conflict {
	out := []Conflict{}
	others := func(r netsetup.SysRoute) (l []string) {
		for _, o := range routes {
			if o.Iface == r.Iface && o.Dst != r.Dst && o.Dst.Addr().Is4() && o.Dst.Bits() > 0 {
				l = append(l, o.Dst.String())
			}
		}
		return l
	}
	seen := map[string]bool{}
	add := func(kind string, p netip.Prefix, a, b Claim) {
		x, y := min(a.Side, b.Side), max(a.Side, b.Side)
		id := kind + " " + p.String() + " " + x + " " + y
		if !seen[id] {
			seen[id] = true
			out = append(out, Conflict{ID: id, Kind: kind, Net: p.String(), A: a, B: b})
		}
	}
	narrow := func(p, q netip.Prefix) netip.Prefix {
		if q.Bits() > p.Bits() {
			return q
		}
		return p
	}
	var whole []netsetup.SysRoute
	for i, r := range routes {
		if r.Dst.Addr().Is4() && r.Dst.Bits() <= 1 && tunnel(r.Iface) && !slices.ContainsFunc(whole, func(o netsetup.SysRoute) bool { return o.Iface == r.Iface }) {
			whole = append(whole, r)
		}
		if !claims(r.Dst) {
			continue
		}
		claim := Claim{config.SystemPrefix + r.Iface, r.Dst.String(), others(r)}
		for _, o := range routes[i+1:] {
			if o.Iface == r.Iface || !claims(o.Dst) || !o.Dst.Overlaps(r.Dst) {
				continue
			}
			if o.Dst == r.Dst && physical(o.Iface, tunnel) && physical(r.Iface, tunnel) {
				continue // a laptop in one network by cable and by Wi-Fi
			}
			p := narrow(r.Dst, o.Dst)
			a, b := claim, Claim{config.SystemPrefix + o.Iface, o.Dst.String(), others(o)}
			if winner(p.Addr().Next()) == o.Iface {
				a, b = b, a
			}
			add("system", p, a, b)
		}
		for _, c := range own {
			if q := netip.MustParsePrefix(c.Net); q.Overlaps(r.Dst) {
				add("mixed", narrow(r.Dst, q), claim, c)
			}
		}
	}
	for i := 1; i < len(whole); i++ {
		a, b := whole[0], whole[i]
		if winner(netip.MustParseAddr("1.1.1.1")) == b.Iface {
			a, b = b, a
		}
		add("default", netip.MustParsePrefix("0.0.0.0/0"), Claim{Side: config.SystemPrefix + a.Iface, Net: a.Dst.String()}, Claim{Side: config.SystemPrefix + b.Iface, Net: b.Dst.String()})
	}
	for i, a := range own {
		for _, b := range own[i+1:] {
			if a.Side == b.Side { // a network can have thousands
				continue
			}
			p, q := netip.MustParsePrefix(a.Net), netip.MustParsePrefix(b.Net)
			if !p.Overlaps(q) {
				continue
			}
			if q.Bits() > p.Bits() { // as in route
				add("own", q, b, a)
			} else {
				add("own", p, a, b)
			}
		}
	}
	slices.SortFunc(out, func(a, b Conflict) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

func (m *Manager) lookForConflicts() {
	routes := sysRoutes()
	addrs := systemAddrs()
	winner := func(ip netip.Addr) string {
		if name, ok := netsetup.WayTo(ip); ok {
			return name
		}
		c, err := net.Dial("udp4", netip.AddrPortFrom(ip, 9).String()) // sends nothing
		if err != nil {
			return ""
		}
		defer c.Close()
		src := addrOf(c.LocalAddr()).Addr()
		for _, a := range addrs {
			if a.prefix.Addr() == src {
				return a.iface
			}
		}
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var own []Claim
	twice := map[string]bool{} // "<adapter> <profile>": another client in the same network
	for _, p := range m.cfg.Profiles {
		c := m.conns[p.ID]
		if c == nil || !p.AcceptRoutes {
			continue
		}
		st, ok := c.running()
		if !ok {
			continue
		}
		for _, ps := range st.Peer {
			for _, a := range addrs {
				if slices.Contains(ps.TailscaleIPs, a.prefix.Addr()) {
					twice[config.SystemPrefix+a.iface+" "+p.ID] = true
				}
			}
			if ps.PrimaryRoutes == nil {
				continue
			}
			for _, r := range ps.PrimaryRoutes.All() {
				if claims(r) {
					own = append(own, Claim{Side: p.ID, Net: r.String()})
				}
			}
		}
	}
	m.conflicts = slices.DeleteFunc(findConflicts(routes, own, tunnel, winner), func(c Conflict) bool {
		return c.Kind == "mixed" && twice[c.A.Side+" "+c.B.Side]
	})
}

func (m *Manager) conflictsLocked() []Conflict {
	out := slices.Clone(m.conflicts)
	for i := range out {
		out[i].Ignored = slices.Contains(m.cfg.Ignored, out[i].ID)
	}
	return out
}

// IgnoreConflict hides a conflict or shows it again.
func (m *Manager) IgnoreConflict(id string, ignore bool) error {
	return m.Update(func(c *config.Config) error {
		c.Ignored = slices.DeleteFunc(c.Ignored, func(x string) bool { return x == id })
		if ignore {
			c.Ignored = append(c.Ignored, id)
		}
		return nil
	})
}
