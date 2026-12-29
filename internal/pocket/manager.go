package pocket

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go4.org/netipx"
	"tailscale.com/net/tsaddr"

	"network-mesh/internal/vault"
	"network-mesh/internal/vault/tsstate"
)

// linkOnly are addresses that lead only to what is next to the phone.
var linkOnly = []netip.Prefix{netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("255.255.255.255/32"), netip.MustParsePrefix("fe80::/10"), netip.MustParsePrefix("ff00::/8")}

// Manager owns the settings and everything that runs because of them. All
// changes go through the settings; reconcile then makes reality match.
type Manager struct {
	dir     string
	ctx     context.Context
	cancel  context.CancelFunc
	kick    chan struct{}
	done    chan struct{}
	book    *book
	gate    *gateway
	hub     *ztHub
	system  *system
	updates updates

	mu      sync.Mutex
	cfg     Config
	running map[string]*running
	failed  map[string]*failure
	closing map[string]chan struct{}
	wipe    map[string]bool // identities to delete before the next start
	keys    map[string]string
	totals  map[string]*traffic
	// kept are the routes of networks that are on. A network that is away for a
	// moment keeps them, so that nothing meant for it goes another way.
	kept map[string][]netip.Prefix
	plan Plan
	// lockdown is Android's "Block connections without VPN".
	lockdown bool
	planned  chan struct{} // closed when the plan changes
	direct   context.Context
	drop     context.CancelFunc // ends the direct connections
	udp      *sharedUDP
	apps     map[string]*life // of the connections of each program, see way.app
	owner    OwnerFunc
	vault    *vault.Vault
	secrets  map[string]*vault.Text // of the networks, as the file has them
}

type running struct {
	network
	sig    string
	ctx    context.Context // ends with the network, and its connections with it
	cancel context.CancelFunc
}

type failure struct {
	sig   string
	err   error
	next  time.Time
	pause time.Duration
}

type traffic struct{ in, out atomic.Int64 }

// Plan is the VPN that the phone should set up.
type Plan struct {
	Gen    int      `json:"gen"`
	On     bool     `json:"on"`
	Addrs  []string `json:"addrs"`
	Routes []string `json:"routes"`
	DNS    string   `json:"dns"`
	Search string   `json:"search"`
	Skip   []string `json:"skip"`
	MTU    int      `json:"mtu"`
}

// New loads the settings from dir. Nothing runs until the VPN is turned on.
// v has the key of the saved secrets, or says why there is none.
func New(dir string, v *vault.Vault) (*Manager, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	cfg, secrets, err := load(dir, v)
	if err != nil {
		return nil, err
	}
	saved, _ := os.ReadDir(netDir(dir, ""))
	for _, e := range saved { // left behind if the app was stopped too early
		if cfg.net(e.Name()) == nil {
			os.RemoveAll(netDir(dir, e.Name()))
		} else {
			tsstate.Move(v, netDir(dir, e.Name()), e.Name())
		}
	}
	m := &Manager{
		dir: dir, cfg: cfg, kick: make(chan struct{}, 1), done: make(chan struct{}), book: openBook(dir, pool),
		vault: v, secrets: secrets,
		hub: &ztHub{dir: dir, vault: v}, system: &phone, running: map[string]*running{}, failed: map[string]*failure{}, closing: map[string]chan struct{}{},
		wipe: map[string]bool{}, keys: map[string]string{}, totals: map[string]*traffic{}, kept: map[string][]netip.Prefix{}, planned: make(chan struct{}),
		udp: &sharedUDP{socks: map[netip.AddrPort]*sharedSocket{}}, apps: map[string]*life{},
	}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.direct, m.drop = context.WithCancel(m.ctx)
	m.totals[""] = &traffic{}
	if err := m.moveSecrets(); err != nil {
		return nil, err
	}
	if m.gate, err = newGateway(m); err != nil {
		return nil, err
	}
	go m.loop()
	return m, nil
}

// Close stops everything.
func (m *Manager) Close() {
	m.cancel()
	<-m.done
	m.gate.close()
}

func (m *Manager) poke() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

func (m *Manager) loop() {
	defer close(m.done)
	for {
		wait := m.reconcile()
		t := time.NewTimer(wait)
		select {
		case <-m.ctx.Done():
			t.Stop()
			m.mu.Lock()
			for id := range m.running {
				m.stopLocked(id)
			}
			closing := slices.Collect(maps.Values(m.closing))
			m.mu.Unlock()
			for _, c := range closing {
				<-c
			}
			m.book.save()
			return
		case <-m.kick:
			t.Stop()
		case <-t.C:
		}
	}
}

// signature changes when a running network must be replaced.
func (n Net) signature() string {
	n.Name, n.Alias, n.On, n.Domains, n.Suffix, n.Exit = "", "", false, nil, "", ""
	b, _ := json.Marshal(n)
	return string(b)
}

func (m *Manager) stopLocked(id string) {
	r := m.running[id]
	delete(m.running, id)
	r.cancel()
	done := make(chan struct{})
	m.closing[id] = done
	go func() {
		r.close()
		m.mu.Lock()
		delete(m.closing, id)
		m.mu.Unlock()
		close(done)
		m.poke()
	}()
}

// reconcile returns when to look again if nothing happens before.
func (m *Manager) reconcile() time.Duration {
	wait := time.Hour
	m.mu.Lock()
	for id, r := range m.running {
		n := m.cfg.net(id)
		if n == nil || !n.On || !m.cfg.On || m.wipe[id] || r.sig != n.signature() {
			m.stopLocked(id)
			continue
		}
		if t, ok := r.network.(*tsNet); ok {
			t.setExit(n.Exit)
			if s := t.status(); s.State == stError { // it did not start, for example without a connection
				m.stopLocked(id)
				m.failLocked(id, r.sig, errors.New(s.Error))
				continue
			}
		}
		if _, ok := r.network.(*tsNet); ok || r.status().State == stOn {
			if f := m.failed[id]; f != nil && r.status().State == stOn {
				delete(m.failed, id)
			}
		}
	}
	for id := range m.wipe {
		if m.running[id] == nil && m.closing[id] == nil {
			os.RemoveAll(netDir(m.dir, id))
			delete(m.wipe, id)
		}
	}
	type job struct {
		n   Net
		key string
	}
	var jobs []job
	if m.cfg.On && m.ctx.Err() == nil {
		for _, n := range m.cfg.Nets {
			if !n.On || m.running[n.ID] != nil || m.closing[n.ID] != nil || m.wipe[n.ID] {
				continue
			}
			if f := m.failed[n.ID]; f != nil && f.sig == n.signature() {
				if left := time.Until(f.next); left > 0 {
					wait = min(wait, left)
					continue
				}
			}
			jobs = append(jobs, job{n, m.keys[n.ID]})
		}
	}
	if m.plan.On != m.cfg.On {
		m.planLocked() // the switch does not wait for the networks
	}
	m.mu.Unlock()

	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Go(func() {
			r, err := m.start(j.n, j.key)
			m.mu.Lock()
			defer m.mu.Unlock()
			if err != nil {
				m.failLocked(j.n.ID, j.n.signature(), err)
				return
			}
			run := &running{network: r, sig: j.n.signature()}
			run.ctx, run.cancel = context.WithCancel(m.ctx)
			m.running[j.n.ID] = run
		})
	}
	wg.Wait()

	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range m.failed {
		if left := time.Until(f.next); left > 0 {
			wait = min(wait, left)
		}
	}
	changed := false
	for i := range m.cfg.Nets {
		n := &m.cfg.Nets[i]
		r := m.running[n.ID]
		if !n.On || !m.cfg.On {
			delete(m.kept, n.ID)
		}
		if r == nil || r.status().State != stOn {
			continue
		}
		m.kept[n.ID] = r.routes()
		if t, ok := r.network.(*tsNet); ok {
			delete(m.keys, n.ID) // used; from now on the saved identity counts
			st, _ := t.running()
			if s := suffixOf(st); s != n.Suffix && (s == "" || m.cfg.mayName(n.ID, s)) {
				n.Suffix, changed = s, true
			}
			for _, p := range t.status().Peers {
				m.book.address(target{Net: n.ID, Node: p.ID})
			}
		}
	}
	for id := range m.kept {
		if m.cfg.net(id) == nil {
			delete(m.kept, id)
		}
	}
	if changed {
		m.saveLocked(m.cfg)
	}
	var ids []string
	for _, n := range m.cfg.Nets {
		ids = append(ids, n.ID)
	}
	m.book.tidy(ids)
	m.book.save()
	m.planLocked()
	return wait
}

// failLocked plans the next try. Without a connection a network cannot start,
// so the tries go on, but ever more rarely.
func (m *Manager) failLocked(id, sig string, err error) {
	f := m.failed[id]
	if f == nil || f.sig != sig {
		f = &failure{sig: sig, pause: 5 * time.Second}
		m.failed[id] = f
	} else {
		f.pause = min(f.pause*2, 5*time.Minute)
	}
	f.err, f.next = err, time.Now().Add(f.pause)
	var e *Error
	if errors.As(err, &e) {
		f.next = time.Now().Add(time.Hour) // only a change by the user helps
	}
}

func (m *Manager) start(n Net, key string) (network, error) {
	if n.closed != "" {
		return nil, bad(n.closed)
	}
	switch n.Kind {
	case KindTailscale:
		return wrap(startTailscale(m.vault, m.dir, n, key, m.system.hostname(), m.poke))
	case KindWireGuard:
		return wrap(startWireGuard(n, m.poke))
	case KindOpenVPN:
		return wrap(startOpenVPN(n, m.poke))
	case KindZeroTier:
		return wrap(startZeroTier(n, m.hub, m.poke))
	}
	return nil, bad("bad_kind", n.Kind)
}

// wrap keeps a nil pointer from looking like a network.
func wrap[T network](n T, err error) (network, error) {
	if err != nil {
		return nil, err
	}
	return n, nil
}

func (m *Manager) planLocked() {
	p := Plan{On: m.cfg.On, DNS: dnsAddr.String(), Search: Zone, MTU: tunMTU, Skip: m.cfg.Skip,
		Addrs: []string{netip.PrefixFrom(selfAddr, selfNet.Bits()).String(), netip.PrefixFrom(self6, 128).String()}}
	if !m.cfg.On {
		p = Plan{Addrs: []string{}, Routes: []string{}, Skip: []string{}}
	} else {
		all := []netip.Prefix{pool, selfNet}
		for _, r := range m.kept {
			all = append(all, r...)
		}
		if m.lockdown {
			// Android lets nothing past the VPN, so what is not ours goes through
			// here as well, and on from the app itself. See pick.
			all = append(all, netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("::/0"))
		} else if m.cfg.Internet != "" || len(m.cfg.Apps) > 0 {
			// With a rule for one program all of them come through here, because
			// the phone knows only one set of routes.
			//
			// Also while that network is away: rather no internet than one that
			// goes past the VPN.
			var rest netipx.IPSetBuilder
			rest.AddPrefix(netip.MustParsePrefix("0.0.0.0/0"))
			rest.AddPrefix(netip.MustParsePrefix("::/0"))
			// What never leaves the Wi-Fi: televisions and printers are found so.
			for _, l := range append(m.system.local(), linkOnly...) {
				if !slices.ContainsFunc(all, l.Overlaps) {
					rest.RemovePrefix(l)
				}
			}
			if s, err := rest.IPSet(); err == nil {
				all = append(all, s.Prefixes()...)
			}
		}
		for _, r := range all {
			p.Routes = append(p.Routes, r.String())
		}
		slices.Sort(p.Routes)
		p.Routes = slices.Compact(p.Routes)
	}
	p.Gen = m.plan.Gen
	a, _ := json.Marshal(p)
	b, _ := json.Marshal(m.plan)
	if string(a) == string(b) && p.Gen > 0 {
		return
	}
	p.Gen++
	m.plan = p
	close(m.planned)
	m.planned = make(chan struct{})
}

// WaitPlan returns the plan as soon as it is another one than gen.
func (m *Manager) WaitPlan(gen int) (Plan, bool) {
	for {
		m.mu.Lock()
		p, c, on := m.plan, m.planned, m.cfg.On
		m.mu.Unlock()
		if p.Gen > gen && p.On == on { // else the switch was turned and a new one is coming
			return p, true
		}
		select {
		case <-c:
		case <-m.ctx.Done():
			return p, false
		}
	}
}

// lostTUN asks for a new device after the system has taken the last one away. If
// it was for another VPN, the phone refuses, and the switch goes off.
func (m *Manager) lostTUN() {
	select {
	case <-m.ctx.Done():
		return
	case <-time.After(time.Second): // not a hundred times a second
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg.On && m.plan.On && m.gate.tun.Load() == nil {
		m.plan.Gen++
		close(m.planned)
		m.planned = make(chan struct{})
	}
}

// SetTUN gives the device of the phone's VPN, or nil when there is none.
func (m *Manager) SetTUN(rw io.ReadWriteCloser) { m.gate.use(rw) }

// Update changes the settings, checks and saves them, and applies them.
func (m *Manager) Update(f func(c *Config) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.cfg.clone()
	if err := f(&next); err != nil {
		return err
	}
	if err := next.check(); err != nil {
		return err
	}
	if err := m.saveLocked(next); err != nil {
		return err
	}
	for i := range next.Nets {
		n := &next.Nets[i]
		old := m.cfg.net(n.ID)
		if old != nil && old.Server != n.Server {
			m.wipe[n.ID] = true // an identity belongs to one server
			n.Suffix, n.Exit = "", ""
		}
		if old == nil || !old.On && n.On || old.signature() != n.signature() {
			delete(m.failed, n.ID)
		}
		if m.totals[n.ID] == nil {
			m.totals[n.ID] = &traffic{}
		}
	}
	if m.cfg.Internet != next.Internet {
		m.dropDirectLocked() // they must not go on past the new choice
	}
	m.moveAppsLocked(m.cfg.Apps, next.Apps)
	m.cfg = next
	m.poke()
	return nil
}

// Config returns a copy of the settings.
func (m *Manager) Config() Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg.clone()
}

func (m *Manager) dropDirectLocked() {
	m.drop()
	m.direct, m.drop = context.WithCancel(m.ctx)
}

// Moved says that the phone has another connection now.
func (m *Manager) Moved() {
	m.mu.Lock()
	m.dropDirectLocked()
	list := slices.Collect(maps.Values(m.running))
	for _, f := range m.failed { // it may work now
		var e *Error
		if !errors.As(f.err, &e) {
			f.next, f.pause = time.Now(), 5*time.Second
		}
	}
	m.mu.Unlock()
	m.hub.moved()
	for _, r := range list {
		r.moved()
	}
	m.poke()
}

// internet returns the network that carries the internet of a program. It is
// empty when that goes the usual way, and nil when the network is away.
func (m *Manager) internet(who owner) (string, network) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// A name that Android asks for without saying for whom goes the usual way.
	id, _ := m.internetLocked(who)
	if r := m.running[id]; r != nil {
		return id, r.network
	}
	return id, nil
}

func (m *Manager) dialDirect(ctx context.Context, network string, dst netip.AddrPort) (net.Conn, error) {
	d := net.Dialer{Timeout: dialTimeout}
	return d.DialContext(ctx, network, dst.String())
}

// way is how one connection goes on from here.
type way struct {
	ctx     context.Context // ends when the connection must
	in, out *atomic.Int64
	dial    func(ctx context.Context, network string, port uint16) (net.Conn, error)
	ping    func(ctx context.Context) error
	app     context.Context // ends when the program gets another way
}

// pick finds the way to an address. An address that belongs to nobody known is
// refused, never sent somewhere else.
func (m *Manager) pick(who owner, ip netip.Addr) (way, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w, err := m.pickLocked(who, ip)
	w.app = m.lifeLocked(who)
	return w, err
}

func (m *Manager) pickLocked(who owner, ip netip.Addr) (way, error) {
	through := func(id string, r *running, find func(ctx context.Context) (netip.Addr, error)) way {
		t := m.totals[id]
		return way{ctx: r.ctx, in: &t.in, out: &t.out,
			dial: func(ctx context.Context, network string, port uint16) (net.Conn, error) {
				to, err := find(ctx)
				if err != nil {
					return nil, err
				}
				return r.dial(ctx, network, netip.AddrPortFrom(to, port))
			},
			ping: func(ctx context.Context) error {
				to, err := find(ctx)
				if err != nil {
					return err
				}
				return r.network.ping(ctx, to)
			}}
	}
	if pool.Contains(ip) {
		t, ok := m.book.lookup(ip)
		if !ok {
			return way{}, errNotIn
		}
		r := m.running[t.Net]
		if r == nil {
			return way{}, errOffline
		}
		return through(t.Net, r, func(ctx context.Context) (netip.Addr, error) { return resolve(ctx, r.network, t) }), nil
	}
	fixed := func(context.Context) (netip.Addr, error) { return ip, nil }
	internet, known := m.internetLocked(who)
	best, bits := "", -1
	if own := m.cfg.Apps[who.ruled(m.cfg.Apps)]; own != "" {
		// Its own network comes first, also where two have the same addresses.
		if longest(m.kept[own], ip) >= 0 {
			if r := m.running[own]; r != nil && r.owns(ip) >= 0 {
				return through(own, r, fixed), nil
			}
			return way{}, errOffline
		}
	}
	for _, n := range m.cfg.Nets {
		if r := m.running[n.ID]; r != nil {
			// The most specific route wins, then the order of the list.
			if b := r.owns(ip); b > bits {
				best, bits = n.ID, b
			}
		}
	}
	for _, list := range m.kept {
		if longest(list, ip) > bits {
			if bits < 0 && tsaddr.IsTailscaleIP(ip) {
				return way{}, errNotIn
			}
			return way{}, errOffline // its own network is away for the moment
		}
	}
	if bits >= 0 {
		return through(best, m.running[best], fixed), nil
	}
	near := slices.ContainsFunc(m.system.local(), func(p netip.Prefix) bool { return p.Contains(ip) })
	if !known && !near {
		return way{}, errOwner
	}
	if internet != "" && !near {
		r := m.running[internet]
		if r == nil || !r.exit() || ip.Is6() && !carries6(r.network) {
			return way{}, errNoExit
		}
		if !ip.IsGlobalUnicast() {
			return way{}, errNotIn
		}
		return through(internet, r, fixed), nil
	}
	if ip.IsLoopback() || !ip.IsGlobalUnicast() || ip == selfAddr || ip == self6 {
		return way{}, errNotIn // the app itself must not become a door to the phone
	}
	if m.cfg.Internet == "" && !near && (!m.lockdown && len(m.cfg.Apps) == 0 || tsaddr.IsTailscaleIP(ip)) {
		return way{}, errNotIn // no route of ours leads there
	}
	t := m.totals[""]
	return way{ctx: m.direct, in: &t.in, out: &t.out, dial: func(ctx context.Context, network string, port uint16) (net.Conn, error) {
		dst := netip.AddrPortFrom(ip, port)
		if network == "udp" && who.src.IsValid() {
			return m.udp.dial(who.src, dst)
		}
		return m.dialDirect(ctx, network, dst)
	}}, nil
}

// resolve finds where a device of the book is now.
func resolve(ctx context.Context, r network, t target) (netip.Addr, error) {
	if t.Node != "" {
		for _, p := range r.status().Peers {
			if p.ID == t.Node && len(p.IPs) > 0 {
				return netip.ParseAddr(p.IPs[0])
			}
		}
		return netip.Addr{}, errNotIn
	}
	if ip, err := netip.ParseAddr(t.Host); err == nil {
		return ip, nil
	}
	return r.lookup(ctx, strings.ToLower(t.Host))
}
