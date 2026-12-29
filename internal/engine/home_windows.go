package engine

import (
	"context"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/home"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/sites"
	"network-mesh/internal/steer"
)

// Devices at home that use this computer as their gateway arrive on the adapter
// for programs too. Windows itself refuses them every other way.

// homeLink is how those devices go on now.
type homeLink struct {
	net  netip.Prefix // theirs, invalid if nobody may
	self netip.Addr
	vpn  int // index of the VPN's adapter, 0 while it is off
	lan  int // of the home network, 0 unless they may go without the VPN
	card int // of the home network
	// direct means that they always go without one.
	direct bool
}

func (l homeLink) on() bool { return l.net.IsValid() }

func (l homeLink) has(src netip.Addr) bool { return l.on() && src != l.self && l.net.Contains(src) }

// how the service has them go on.
func (l homeLink) how() string {
	switch {
	case !l.on():
		return ""
	case l.vpn != 0:
		return netsetup.HomeApp
	case l.lan != 0:
		return netsetup.HomeRouter
	}
	return ""
}

func (l homeLink) index() int {
	if l.vpn != 0 {
		return l.vpn
	}
	return l.lan
}

type homeState struct {
	mu     sync.Mutex
	set    bool // whether there may be packets of devices here at all
	own    map[netip.Addr]bool
	ownAt  time.Time
	now    homeLink
	status string
	moved  netip.Prefix // the computer's address now
	open   time.Time
	seen   map[netip.Addr]*homeDevice
	mac    string // of the router
	macAt  time.Time
	missed int // how often it has not answered since
	visits *visits

	servers []netip.Addr // of VPNs, which go past the app,
	out     []netip.Addr // and so does what the app itself sends by the card
	changed func()
	copies  []netip.Addr // of devices whose packets the service copies
}

type homeDevice struct{ asked, answered time.Time }

// homeRecent is how long a device stays in the list.
const homeRecent = 3 * time.Minute

func (s *homeState) link() homeLink {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now
}

func (s *homeState) leaving() (l homeLink, out, copies []netip.Addr) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now, slices.Concat(s.servers, s.out), s.copies
}

func (s *homeState) mark(ip netip.Addr, answered bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.seen[ip]
	if d == nil {
		if s.seen == nil {
			s.seen = map[netip.Addr]*homeDevice{}
		}
		if len(s.seen) >= 1024 {
			return
		}
		d = &homeDevice{}
		s.seen[ip] = d
	}
	if d.asked = time.Now(); answered {
		d.answered = d.asked
	}
}

// passed is told about the devices that Windows passes on by itself.
func (s *homeState) passed() netsetup.Seen {
	var tap sites.Tap
	return netsetup.Seen{
		Device: func(ip netip.Addr, answered bool) {
			if l := s.link(); l.has(ip) && l.how() == netsetup.HomeRouter {
				s.mark(ip, answered && l.direct)
			}
		},
		Packet: func(b []byte) {
			site := tap.Packet(b, time.Now())
			if site == "" {
				return
			}
			src := netip.AddrFrom4([4]byte(b[12:16]))
			if l := s.link(); !l.has(src) || l.how() != netsetup.HomeRouter {
				return
			}
			if found := s.visits.listener(src); found != nil {
				found(site)
			}
		},
	}
}

// theirs reports whether a packet comes from another device than this computer,
// whatever the state is now: such a one must never go on as if it were ours.
func (s *homeState) theirs(src netip.Addr) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.set || !src.Is4() {
		return false
	}
	// It may be new, or belong to another device by now.
	if age := time.Since(s.ownAt); age > 3*time.Second || !s.own[src] && age > time.Second {
		addrs, err := net.InterfaceAddrs()
		if err != nil {
			return true
		}
		s.own, s.ownAt = map[netip.Addr]bool{}, time.Now()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil {
				s.own[p.Addr().Unmap()] = true
			}
		}
	}
	return !s.own[src]
}

// wayOf decides about a connection of a device. theirs is false for one of this
// computer.
func (s *homeState) wayOf(network string, src, dst netip.AddrPort) (way *steer.Way, theirs bool) {
	if !s.theirs(src.Addr()) {
		return nil, false
	}
	l := s.link()
	if !l.has(src.Addr()) {
		return nil, true
	}
	s.mark(src.Addr(), false)
	index := l.index()
	if index == 0 {
		return nil, true
	}
	if index == l.card {
		return nil, true // Windows itself passes it on, only not at this moment
	}
	w := wayThrough(index)
	w.Valid = func() bool { n := s.link(); return n.has(src.Addr()) && n.index() == index }
	dial, listen := w.Dial, w.Listen
	found := s.visits.listener(src.Addr())
	w.Dial = func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
		c, err := dial(ctx, dst)
		if err != nil {
			return nil, err
		}
		s.mark(src.Addr(), true)
		if found != nil && dst.Port() == 443 {
			c = sites.Conn(c, found)
		}
		return c, nil
	}
	w.Listen = func(dst netip.AddrPort) (net.PacketConn, error) {
		c, err := listen(dst)
		if err != nil {
			return nil, err
		}
		if found != nil {
			c = sites.PacketConn(c, found)
		}
		return &homePackets{PacketConn: c, answered: func() { s.mark(src.Addr(), true) }}, nil
	}
	return w, true
}

type homePackets struct {
	net.PacketConn
	answered func()
}

func (p *homePackets) ReadFrom(b []byte) (int, net.Addr, error) {
	n, from, err := p.PacketConn.ReadFrom(b)
	if err == nil {
		p.answered()
	}
	return n, from, err
}

// Windows ignores which adapter a socket is bound to once that one passes on the
// packets of others. So nothing that comes to the app can leave by the card of the
// home network while devices use it. The service gives such addresses a route of
// their own instead, and the next packet does not come here.

// homeOut and homeServers are how many addresses have such a route.
const homeOut, homeServers = 448, 64

// pastUs asks for that route. Nobody but programs that carry a VPN can have one,
// because it is there for the whole computer.
func (s *homeState) pastUs(dst netip.Addr, server bool) *steer.Way {
	if !netsetup.Outside(dst) || netsetup.CardTo(dst, s.link().card) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.Contains(s.servers, dst) || slices.Contains(s.out, dst) && !server {
		return steer.Later
	}
	// A new list, because the last order has the old one.
	add := func(l []netip.Addr, most int) []netip.Addr {
		return append(slices.Clone(l[max(0, len(l)-most+1):]), dst)
	}
	if server {
		s.servers = add(s.servers, homeServers)
	} else {
		s.out = add(s.out, homeOut)
	}
	if s.changed != nil {
		s.changed()
	}
	return steer.Later
}

const systemPID = 4 // of Windows itself with its drivers

// ofWindows are the ports from which it asks for the names of devices.
var ofWindows = []uint16{137, 138}

// vpnPrograms carry a VPN, so what they send must not go through a VPN again.
var vpnPrograms = []string{"openvpn.exe", "wireguard.exe", "tailscaled.exe", "zerotier-one_x64.exe", "zerotier-one_x86.exe", "zerotier-one.exe", "netbird.exe", "network-mesh.exe"}

// isWireGuard reports whether a socket belongs to a WireGuard connection. It is
// the driver's, but Windows may count it as one of the program that has turned the
// connection on.
func isWireGuard(pid uint32) bool {
	if pid == systemPID {
		return true
	}
	if pid == 0 || int(pid) == os.Getpid() {
		return false
	}
	name := strings.ToLower(filepath.Base(steer.Path(pid)))
	return name == "wireguard.exe" || name == "network-mesh.exe"
}

// ofOurs decides about a connection of this computer that has no rule of its own
// and whose usual way is the adapter index. false means that nothing is special.
func (s *homeState) ofOurs(network string, pid uint32, from, to netip.AddrPort, index int) (*steer.Way, bool) {
	src, dst := from.Addr(), to.Addr()
	// WireGuard itself. Its own VPN is the usual way of everything once it takes
	// the whole internet, so its packets would come back to it.
	l := s.link()
	if network == "udp" && isWireGuard(pid) && !(pid == systemPID && slices.Contains(ofWindows, from.Port())) {
		if w := s.pastUs(dst, true); w != nil {
			return w, true
		}
		// A server in a private network. Another VPN may lead there.
		usual := netsetup.Usual(dst)
		if usual == netsetup.UsualOut() && (l.how() != "" || usual != netsetup.CardTo(dst, l.card)) {
			return nil, true // it would come back here
		}
		return nil, false
	}
	if l.how() == "" || !src.Is4() {
		return nil, false
	}
	if src != l.self && index != l.card { // neither bound to the card nor on its way there
		return nil, false
	}
	name := strings.ToLower(filepath.Base(steer.Path(pid)))
	if int(pid) != os.Getpid() && !slices.Contains(vpnPrograms, name) {
		if index == 0 { // it may have a rule
			return nil, false
		}
		if l.vpn == 0 {
			return nil, true // Windows itself passes it on, only not at this moment
		}
		// The device may want the same address, and it must not get past the VPN.
		// So the computer uses the VPN too, for as long as it is shared.
		return wayThrough(l.vpn), true
	}
	w := s.pastUs(dst, name == "openvpn.exe")
	if network == "tcp" {
		// It has the address of the adapter for programs and keeps it, so only a new
		// one can work. The program learns that at once.
		return nil, true
	}
	return w, true
}

func homeNet(c config.Config) *netsetup.Home {
	if c.Home == nil {
		return nil
	}
	p, err := netip.ParsePrefix(c.Home.Prefix)
	if err != nil {
		return nil
	}
	return &netsetup.Home{Iface: c.Home.Iface, Prefix: p.Masked().String()}
}

// homeLocked looks where the devices can go now. agreed means that the
// administrator has set Windows up for that. rules means that programs have ways
// of their own: then everything goes to the app, and nothing that comes there can
// leave by the card.
func (m *Manager) homeLocked(agreed, rules bool) {
	h, s := m.cfg.Home, &m.steering.home
	if !netsetup.HomeWorks {
		h = nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Windows may still be set up for devices after they are gone from the
	// settings, until the administrator agrees.
	before := s.now
	s.now, s.set = homeLink{}, h != nil || agreed
	if h == nil {
		s.status, s.open, s.seen = "", time.Time{}, nil
		return
	}
	if !agreed {
		s.status = home.Stopped
		return
	}
	was := netip.MustParsePrefix(h.Prefix)
	i := slices.IndexFunc(systemAddrs(), func(a sysAddr) bool { return a.iface == h.Iface && a.prefix.Masked() == was.Masked() })
	if time.Since(s.macAt) > 15*time.Second && h.MAC != "" {
		s.macAt = time.Now()
		if router, err := netip.ParseAddr(h.Router); err == nil {
			go func() { // it can take seconds
				mac := home.MACOf(router)
				s.mu.Lock()
				// A router may miss a question or two.
				if s.missed++; mac != "" || s.missed > 2 {
					s.mac, s.missed = mac, 0
				}
				s.mu.Unlock()
				m.poke()
			}()
		}
	}
	if i < 0 {
		s.mac, s.macAt = "", time.Time{} // it may be another network next time
	}
	if i < 0 || h.MAC != "" && s.mac != h.MAC {
		s.status = home.Away
		return
	}
	s.moved = systemAddrs()[i].prefix
	l := homeLink{net: was.Masked(), self: s.moved.Addr()}
	if x, err := net.InterfaceByName(h.Iface); err == nil {
		l.card = x.Index
	}
	if l.direct = h.VPN == home.Direct; l.direct {
		l.lan = l.card
	} else if iface, _ := config.SystemInterface(h.Net); iface != "" {
		if x, err := net.InterfaceByName(iface); err == nil && x.Flags&net.FlagUp != 0 {
			l.vpn = x.Index
		}
	}
	// Windows passes the devices on by its own routes, so a VPN that takes the whole
	// internet of the computer would get them as well.
	whole := len(m.steering.greedy) > 0 || int(netsetup.UsualOut()) != l.card
	switch s.status = home.Works; {
	case l.vpn != 0 && slices.ContainsFunc(m.steering.greedy, func(g string) bool { return config.SystemPrefix+g == h.Net }):
		s.status = home.Greedy
	case l.direct && whole:
		s.status = home.Greedy
	case rules && (l.direct || l.vpn == 0 && time.Now().Before(s.open)):
		s.status = home.Rules
	case m.steering.err != nil:
		s.status = home.Failed
	case l.vpn != 0 || l.direct:
	case time.Now().Before(s.open) && !whole:
		s.status = home.Open
		l.lan = l.card
	default:
		s.status = home.Down
	}
	if s.status == home.Greedy || s.status == home.Failed || s.status == home.Rules {
		l.vpn, l.lan = 0, 0 // the card passes nothing on then
	}
	if s.changed = m.poke; l.how() != before.how() || l.card != before.card {
		s.servers, s.out = nil, nil // the routes may be others now
	}
	s.now = l
}

// FreeHome lets the devices go without the VPN for a while.
func (m *Manager) FreeHome(on bool) {
	s := &m.steering.home
	s.mu.Lock()
	if s.open = (time.Time{}); on {
		s.open = time.Now().Add(home.OpenTime)
	}
	s.mu.Unlock()
	m.poke()
}

// Home returns the state for the window.
func (m *Manager) Home() home.State {
	m.mu.Lock()
	h, failed := m.cfg.Home, m.steering.err
	m.mu.Unlock()
	out := home.State{Supported: netsetup.HomeWorks, Devices: []home.Device{}}
	if h == nil || !out.Supported {
		return out
	}
	s := &m.steering.home
	s.mu.Lock()
	defer s.mu.Unlock()
	out.On, out.VPN, out.Status = true, h.VPN, s.status
	if out.Status == "" {
		out.Status = home.Stopped // not looked yet
	}
	if out.Status == home.Failed && failed != nil {
		out.Error = failed.Error()
	}
	if out.Status == home.Open {
		out.Open = s.open.Unix()
	}
	was, err := netip.ParsePrefix(h.Prefix)
	if err != nil {
		return out
	}
	own := was
	if s.moved.IsValid() && s.now.on() && s.moved != was {
		own = s.moved
		out.Moved, out.Was = true, was.Addr().String()
	}
	out.Numbers = home.LAN{Iface: h.Iface, Prefix: own}.Numbers(home.PublicDNS)
	out.Numbers.V6 = home.Sixth(h.Iface)
	for ip, d := range s.seen {
		if time.Since(d.asked) > homeRecent {
			delete(s.seen, ip)
			continue
		}
		out.Devices = append(out.Devices, home.Device{IP: ip.String(), Works: time.Since(d.answered) < homeRecent})
	}
	slices.SortFunc(out.Devices, func(a, b home.Device) int { return strings.Compare(a.IP, b.IP) })
	return out
}

func (m *Manager) sharedHome() home.State { return m.Home() }

// homeEnds: the program itself carries the devices on.
func homeEnds() bool { return true }

// hear has the names of sites reported to the list.
func (m *Manager) hear() {
	s := &m.steering.home
	s.mu.Lock()
	defer s.mu.Unlock()
	s.visits = &m.visits
}

// copyFrom says whose packets are wanted now. On Windows they are read here.
func (m *Manager) copyFrom(ips []netip.Addr) {
	s := &m.steering.home
	slices.SortFunc(ips, netip.Addr.Compare)
	s.mu.Lock()
	same := slices.Equal(s.copies, ips)
	s.copies = ips
	s.mu.Unlock()
	if !same {
		m.poke()
	}
}

func homeListens() {}

// homeNames: on Windows they come as soon as they are read.
func homeNames() []home.Name { return nil }

// hearing reports whether everything is set up for the devices.
func hearing(home.State, []VisitDevice) bool { return true }

func hardwareOf(ip netip.Addr, _ map[netip.Addr]neighbor) string { return home.MACOf(ip) }
