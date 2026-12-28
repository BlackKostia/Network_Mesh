package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"tailscale.com/ipn/ipnstate"

	"network-mesh/internal/config"
	"network-mesh/internal/netsetup"
)

// With AllApps, every device of every network has an address on the virtual
// adapter, and the system asks the app about names in the networks. So any
// program reaches a device by its name, and no program needs to know about the
// proxy or about ports.

// AllAppsState says how that works right now.
type AllAppsState struct {
	Supported bool `json:"supported"`
	// Ready means that turning it on does not need the administrator.
	Ready bool `json:"ready"`
	// State is off, permit, starting, on or error.
	State string `json:"state"`
	Error string `json:"error,omitempty"`
	// Names is ok, wait or blocked: whether the system asks the app.
	Names string `json:"names"`
	// NoShort means that names without a dot, such as "nas", do not work while
	// the others do. See checkNames.
	NoShort bool `json:"noShort,omitempty"`
	// ByFile means that the system does not ask the app, and finds the names
	// that are known now in its hosts file instead.
	ByFile bool `json:"byFile,omitempty"`
	// Guards are programs that may keep the questions away, if names are blocked.
	Guards []string `json:"guards,omitempty"`
	// Why says what this system lacks for names, if they are blocked.
	Why string `json:"why,omitempty"`
	// Other lists networks whose names another program answers for, usually
	// the official client that is connected to the same network.
	Other  []string `json:"other"`
	Active int64    `json:"active"`
	Bytes  int64    `json:"bytes"`
}

type namesState struct {
	code       string
	shortFails int // how many looks in a row did not find a short name
	other      []string
	since      time.Time // when it was turned on
	last       time.Time // of the last look
	busy       bool

	// While the system does not ask, see mendNames.
	failing time.Time         // since when
	again   time.Time         // when the rules were last applied again
	file    map[string]string // what the hosts file was told to have
	byFile  bool
	guards  []string
	why     string
}

func nodeByID(st *ipnstate.Status, id string) *ipnstate.PeerStatus {
	for _, p := range st.Peer {
		if string(p.ID) == id {
			return p
		}
	}
	return nil
}

// lookupNode is lookupPeer for the stable ID.
func lookupNode(st *ipnstate.Status, host string) (string, bool) {
	ip, ok := lookupPeer(st, host)
	if !ok {
		return "", false
	}
	for _, p := range st.Peer {
		if slices.Contains(p.TailscaleIPs, ip) {
			return string(p.ID), true
		}
	}
	return "", false
}

func allAppsPermitted(c config.Config, have netsetup.Plan) bool {
	c.Bridges, c.Programs = nil, nil
	want := Plan("", c) // without programs
	return want.DNS != "" && want.DNS == have.DNS && want.Addr == have.Addr && slices.Contains(have.Routes, c.Settings.PoolNet)
}

// SetAllApps turns the mode on or off. Turning it off keeps what the
// administrator has set up, unless remove is true or there is nothing yet.
func (m *Manager) SetAllApps(on, remove bool) error {
	return m.Update(func(c *config.Config) error {
		if !on && (remove || netsetup.Applied().DNS == "") {
			c.Settings.PoolNet = ""
		}
		c.Settings.AllApps = on
		return nil
	})
}

// startAllApps opens the addresses of the book on the adapter.
func (m *Manager) startAllApps(ctx context.Context, l *link) error {
	a, err := m.adapterLocked()
	if err != nil {
		return err
	}
	pool, err := netip.ParsePrefix(m.cfg.Settings.PoolNet)
	if err != nil {
		return err
	}
	b := openBook(m.dir, pool)
	m.book, m.names = b, namesState{since: time.Now()}
	const id = "all apps"
	a.add(&vroute{dst: pool, cnt: l.cnt, ctx: ctx, bridge: id,
		dial: func(ctx context.Context, network string, dst netip.AddrPort) (net.Conn, error) {
			t, ok := b.lookup(dst.Addr())
			if !ok {
				return nil, ErrNotInNetwork
			}
			return m.dialTarget(ctx, network, t, dst.Port())
		},
		ping: func(ctx context.Context, dst netip.Addr) error {
			t, ok := b.lookup(dst)
			if !ok {
				return ErrNotInNetwork
			}
			if r, _, ok := m.reserveOf(t); ok {
				return m.pingReserve(ctx, r)
			}
			c, ip, err := m.locate(ctx, t)
			if err != nil {
				return err
			}
			res, err := c.ping(ctx, ip)
			if err == nil && res.Err != "" {
				err = errors.New(res.Err)
			}
			return err
		}})
	l.closers = append(l.closers, func() {
		a.remove(id)
		if m.names.file != nil {
			a.order(netsetup.NamesOrder{})
		}
		b.save()
		m.book = nil // links stop only while the manager is locked
	})
	return nil
}

// reserveOf finds the reserve that a target belongs to.
func (m *Manager) reserveOf(t target) (config.Reserve, int, bool) {
	cfg := m.Config()
	if t.Reserve != "" {
		for _, r := range cfg.Reserves {
			if r.ID == t.Reserve && r.Enabled {
				return r, 0, true
			}
		}
		return config.Reserve{}, 0, false
	}
	if t.Node != "" {
		return reserveOfNode(&cfg, t.Net, t.Node)
	}
	return reserveIn(&cfg, t.Net, t.Host)
}

// locate finds the network and the address there for a target.
func (m *Manager) locate(ctx context.Context, t target) (*conn, netip.Addr, error) {
	host := t.Host
	c := m.conn(t.Net)
	if t.Net == "" {
		s, _ := m.site(t.Host)
		c = m.conn(s.Profile)
	}
	if c == nil {
		return nil, netip.Addr{}, ErrOffline
	}
	if t.Node != "" {
		st, ok := c.running()
		if !ok {
			return nil, netip.Addr{}, ErrOffline
		}
		p := nodeByID(st, t.Node)
		if p == nil || len(p.TailscaleIPs) == 0 {
			return nil, netip.Addr{}, ErrNotInNetwork
		}
		return c, p.TailscaleIPs[0], nil
	}
	ip, err := c.resolve(ctx, host)
	return c, ip, err
}

func (m *Manager) dialTarget(ctx context.Context, network string, t target, port uint16) (net.Conn, error) {
	if r, first, ok := m.reserveOf(t); ok {
		return m.dialReserve(ctx, r, first, "", network, port)
	}
	if t.Reserve != "" {
		return nil, ErrNotInNetwork
	}
	if t.Net == "" {
		// The user may have moved the site to another network since.
		s, ok := m.site(t.Host)
		if !ok {
			return nil, fmt.Errorf("%s: %w", t.Host, ErrNotInNetwork)
		}
		return m.dialSite(ctx, s, network, t.Host, port)
	}
	c, ip, err := m.locate(ctx, t)
	if err != nil {
		return nil, err
	}
	return c.srv.Dial(ctx, network, netip.AddrPortFrom(ip, port).String())
}

// reconcileBookLocked gives every device its address before anybody asks, so
// that the window can show it, and looks from time to time whether names work.
func (m *Manager) reconcileBookLocked() {
	if m.book == nil {
		return
	}
	var ids []string
	for _, p := range m.cfg.Profiles {
		ids = append(ids, p.ID)
		c := m.conns[p.ID]
		if c == nil {
			continue
		}
		if st, ok := c.running(); ok {
			for _, ps := range st.Peer {
				if !ps.ShareeNode && len(ps.TailscaleIPs) > 0 {
					m.book.address(target{Net: p.ID, Node: string(ps.ID)})
				}
			}
		}
	}
	m.book.tidy(ids)
	m.book.save()
	pause := time.Minute
	if m.names.code != "ok" {
		pause = 4 * time.Second
	} else if m.names.byFile {
		pause = 15 * time.Second  // new devices have to get into the file
		if netsetup.OnlyHosts() { // nobody else is asked then
			pause = 5 * time.Second
		}
	} else if m.names.shortFails == 1 {
		// Programs, this one too, may use an old /etc/resolv.conf for 5 seconds.
		pause = 6 * time.Second
	}
	if !m.names.busy && time.Since(m.names.last) > pause {
		m.names.busy = true
		go m.checkNames(m.book)
	}
}

// checkNames asks the system for names of the networks, as a program would.
func (m *Manager) checkNames(b *book) {
	ctx, cancel := context.WithTimeout(m.ctx, 20*time.Second)
	defer cancel()
	ask := func(name string) netip.Addr {
		// Windows waits long for an answer that never comes.
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", name)
		if err != nil || len(ips) == 0 {
			return netip.Addr{}
		}
		return ips[0].Unmap()
	}
	vnet, _ := netip.ParsePrefix(m.Config().Settings.VirtualNet)
	// Without a way to ask the app, others would get the question.
	ok := !netsetup.OnlyHosts() && ask(fmt.Sprintf("%s%x.%s.", probe, rand.Uint64(), AliasZone)) == dnsAddr(vnet)
	byFile := m.mendNames(ctx, ok, ask)
	short := fmt.Sprintf("%s%x", probe, rand.Uint64())
	if byFile {
		ok, short = true, fileProbe
	}
	var other []string
	for _, p := range m.Config().Profiles {
		c := m.conn(p.ID)
		if !ok || c == nil {
			continue
		}
		st, running := c.running()
		if !running {
			continue
		}
		for _, ps := range st.Peer {
			if ps.DNSName == "" || ps.ShareeNode {
				continue
			}
			want, have := b.find(target{Net: p.ID, Node: string(ps.ID)})
			// Without an answer nobody else is responsible.
			if got := ask(normalizeHost(ps.DNSName) + "."); have && got.IsValid() && got != want {
				if t, mine := b.lookup(got); !mine || t.Node != string(ps.ID) {
					other = append(other, p.ID)
				}
			}
			break
		}
	}
	// The system itself completes a name without a dot. On Linux it learns the
	// ending from /etc/resolv.conf, which systemd-resolved does not keep up to
	// date everywhere: it can be a file of its own.
	never := byFile && netsetup.OnlyHosts() // the file has no such names
	noShort := ok && (never || ask(short) != dnsAddr(vnet))
	late := ctx.Err() != nil // then it is not known
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.book != b {
		m.names.busy = false
		return
	}
	n := &m.names
	n.busy, n.last, n.other, n.byFile = false, time.Now(), other, byFile
	if !noShort {
		n.shortFails = 0
	} else if never {
		n.shortFails = 2
	} else if !late {
		n.shortFails++
	}
	switch {
	case ok:
		n.code = "ok"
	case time.Since(n.since) > 15*time.Second && (n.again.IsZero() || time.Since(n.failing) > mendFor):
		if n.code != "blocked" {
			n.guards, n.why = netsetup.Guards(), netsetup.NamesWhy()
		}
		n.code = "blocked"
	default:
		n.code = "wait"
	}
}

const (
	fileProbe  = probe + "file" // is only in the hosts file
	againAfter = 5 * time.Second
	fileAfter  = 15 * time.Second
	mendFor    = 35 * time.Second
)

// mendNames helps when the system does not ask the app about names. First the
// rules are applied again, which is enough if something has removed or hidden
// them. If another program keeps the questions away, the names go into the
// hosts file. It reports whether the system finds them there.
func (m *Manager) mendNames(ctx context.Context, ok bool, ask func(string) netip.Addr) (byFile bool) {
	m.mu.Lock()
	n, a, b := &m.names, m.adapter, m.book
	if a == nil || !netsetup.CanOrderNames || b == nil {
		m.mu.Unlock()
		return false
	}
	if ok {
		if n.file != nil && a.order(netsetup.NamesOrder{}) {
			n.file = nil
		}
		n.failing = time.Time{}
		m.mu.Unlock()
		return false
	}
	if n.failing.IsZero() {
		n.failing = time.Now()
	}
	failing, file := time.Since(n.failing), n.file
	again := failing > againAfter && time.Since(n.again) > time.Minute
	m.mu.Unlock()

	order := netsetup.NamesOrder{Again: again, Hosts: file}
	if failing > fileAfter || file != nil || netsetup.OnlyHosts() {
		order.Hosts = m.fileNames(ctx)
	}
	vnet, _ := netip.ParsePrefix(m.Config().Settings.VirtualNet)
	there := func() bool { return ask(fileProbe+"."+AliasZone+".") == dnsAddr(vnet) }
	// On Linux others may write that file too.
	lost := file != nil && netsetup.OnlyHosts() && !there()
	changed, until := again || lost || !maps.Equal(order.Hosts, file), time.Now().Add(7*time.Second)
	if changed {
		if !a.order(order) {
			return false
		}
		m.mu.Lock()
		if m.book != b { // turned off meanwhile
			if m.names.file != nil { // and on again
				m.names.file, m.names.again = nil, time.Time{}
			}
			m.mu.Unlock()
			a.order(netsetup.NamesOrder{})
			return false
		}
		if m.names.file = order.Hosts; again {
			m.names.again = time.Now()
		}
		m.mu.Unlock()
		select { // the service and the system need a moment
		case <-ctx.Done():
		case <-time.After(1500 * time.Millisecond):
		}
	}
	if order.Hosts == nil {
		return false
	}
	// Go itself looks into a file that has changed only after five seconds.
	for {
		if there() {
			return true
		}
		if !changed || !netsetup.OnlyHosts() {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(500 * time.Millisecond):
		}
		changed = time.Now().Before(until)
	}
}

// fileNames lists the names that are known now with their addresses.
func (m *Manager) fileNames(ctx context.Context) map[string]string {
	const enough = 1000 // names; more do not fit into one order
	cfg := m.Config()
	vnet, _ := netip.ParsePrefix(cfg.Settings.VirtualNet)
	out := map[string]string{fileProbe + "." + AliasZone: dnsAddr(vnet).String()}
	add := func(name string) {
		if name = normalizeHost(name); len(out) >= enough || out[name] != "" {
			return
		}
		if ip, ours, err := m.lookupName(ctx, name); err == nil && ours && ip.IsValid() {
			out[name] = ip.String()
		}
	}
	for _, s := range cfg.Sites {
		if s.AllApps {
			add(s.Host)
		}
	}
	for _, r := range cfg.Reserves {
		if r.Enabled {
			add(r.Name + "." + AliasZone)
		}
	}
	for _, p := range cfg.Profiles {
		c := m.conn(p.ID)
		if c == nil {
			continue
		}
		st, ok := c.running()
		if !ok {
			continue
		}
		for _, id := range st.Peers() {
			if ps := st.Peer[id]; ps.DNSName != "" && len(ps.TailscaleIPs) > 0 {
				short, _, _ := strings.Cut(ps.DNSName, ".")
				add(ps.DNSName)
				add(short + "." + p.Alias + "." + AliasZone)
				add(short + "." + AliasZone)
			}
		}
	}
	return out
}

func (m *Manager) allAppsStateLocked(have netsetup.Plan) AllAppsState {
	s := AllAppsState{Supported: netsetup.Supported(), Ready: allAppsPermitted(m.cfg, have), State: "off", Other: []string{}}
	if !m.cfg.Settings.AllApps {
		return s
	}
	l := m.links["all"]
	switch {
	case !s.Ready:
		s.State = "permit"
	case l == nil:
		s.State = "starting"
	case l.err != nil:
		s.State, s.Error = "error", l.err.Error()
	default:
		s.State = "on"
		s.Names, s.Other = m.names.code, append(s.Other, m.names.other...)
		s.ByFile = s.Names == "ok" && m.names.byFile
		if s.Names == "blocked" {
			s.Guards, s.Why = m.names.guards, m.names.why
		}
		s.NoShort = s.Names == "ok" && m.names.shortFails > 1
		if s.Names == "" {
			s.Names = "wait"
		}
		s.Active = l.cnt.active.Load()
		s.Bytes = l.cnt.toPeer.Load() + l.cnt.toTarget.Load()
	}
	return s
}
