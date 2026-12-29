// Package engine runs several Tailscale nodes in one process and carries
// traffic between them and this computer.
package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"

	"network-mesh/internal/config"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/vault"
)

func init() {
	// tsnet falls back to these variables, which would silently give every
	// network the same key or server.
	for _, v := range []string{"TS_AUTHKEY", "TS_AUTH_KEY", "TS_CONTROL_URL", "TS_CLIENT_SECRET", "TS_CLIENT_ID", "TS_ID_TOKEN", "TS_AUDIENCE"} {
		os.Unsetenv(v)
	}
}

// Manager owns the configuration and everything that runs because of it. All
// changes go through the configuration; reconcile then makes reality match.
type Manager struct {
	dir    string
	ctx    context.Context
	cancel context.CancelFunc
	kick   chan struct{}
	done   chan struct{}

	mu       sync.Mutex
	cfg      config.Config
	conns    map[string]*conn
	closing  map[string]*conn  // stopped nodes that have not finished shutting down
	wipe     map[string]bool   // networks whose saved identity must go before the next start
	authKeys map[string]string // one-time keys, kept in memory only
	links    map[string]*link  // by "b:"+bridge ID or "f:"+forward ID
	gates    map[string]*gate  // by bridge ID
	proxy    *proxy
	proxyErr string
	adapter  *adapter // nil until a bridge needs it
	// adapterGen changes when the adapter does, which rebuilds its bridges.
	adapterGen int
	book       *book // addresses for AllApps, nil without it
	names      namesState
	reserves   reserves
	watches    watches
	programs   programs
	steering   steering
	comp       computers
	secrets    keeper
	conflicts  []Conflict
	vpnNames   map[string]string // by ID
	vpnDevs    map[string]string // the adapters of those that are on
	vpnApart   []string          // the adapters of those that only chosen programs use
	nearby     nearby
	cards      map[string]string // hardware addresses of peers, by their ID
	routers    routers
	visits     visits
	official   officialClient // of Tailscale
	netbird    officialClient
	stats      *stats
	measured   chan struct{} // closed once the statistics are saved
	files      files
	recovery   *config.Recovery
	news       string // see State.UpdatedFrom
}

// New loads the configuration from dir and starts everything that is enabled.
func New(dir string) (*Manager, error) {
	news := updatedFrom(dir)
	cfg, recovery, err := config.LoadSafe(dir)
	if err != nil {
		return nil, err
	}
	if recovery != nil {
		log.Printf("the settings could not be read (%s), the old file is %q", recovery.Kind, recovery.File)
		if recovery.Kind == "reset" { // the identities may still be of use with the old file
			os.Rename(profileDir(dir, ""), filepath.Join(dir, "networks.saved-"+time.Now().Format("2006-01-02-150405")))
		}
	}
	for i := range cfg.Profiles { // saved by a version that did not check
		if p := &cfg.Profiles[i]; p.LastSuffix != "" && !mayHold(&cfg, p.ID, p.LastSuffix) {
			p.LastSuffix = ""
		}
	}
	// Identities of removed networks can be left behind if the program was
	// killed before it deleted them.
	saved, _ := os.ReadDir(profileDir(dir, ""))
	for _, e := range saved {
		// After a loss of the settings they are all that is left of a network.
		if cfg.Profile(e.Name()) == nil && recovery == nil {
			os.RemoveAll(profileDir(dir, e.Name()))
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		dir: dir, ctx: ctx, cancel: cancel, cfg: cfg,
		kick: make(chan struct{}, 1), done: make(chan struct{}),
		conns: map[string]*conn{}, closing: map[string]*conn{}, wipe: map[string]bool{},
		authKeys: map[string]string{}, links: map[string]*link{}, gates: map[string]*gate{},
		official: officialClient{from: askTailscale}, netbird: officialClient{from: askNetBird}, stats: loadStats(dir), measured: make(chan struct{}), recovery: recovery, news: news,
	}
	m.secrets.vault = vault.Open(dir, InService)
	m.comp.vault = m.secrets.vault
	if err := m.loadInvites(); err != nil {
		cancel()
		return nil, err
	}
	if err := m.loadComputers(); err != nil {
		cancel()
		return nil, err
	}
	if err := m.loadRouters(); err != nil {
		cancel()
		return nil, err
	}
	m.settleSecrets() // before the networks start
	if err := m.loadVisits(); err != nil {
		cancel()
		return nil, err
	}
	registerFiles()
	managers.Store(m, true)
	go m.loop()
	go m.measure()
	go m.servePrograms()
	go m.watchVPNs()
	go m.watchRouters()
	go m.watchVisits()
	go m.watchSleep()
	go m.watchThings()
	return m, nil
}

// Close stops everything and waits for the nodes to shut down.
func (m *Manager) Close() {
	managers.Delete(m)
	m.cancel()
	<-m.measured
	<-m.done
}

// Refresh applies the configuration again, for example after the administrator
// has set up the network.
func (m *Manager) Refresh() { m.poke() }

func (m *Manager) poke() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

func (m *Manager) loop() {
	defer close(m.done)
	tick := time.NewTicker(5 * time.Second) // retries, such as a busy port
	defer tick.Stop()
	var looked time.Time
	for {
		m.settleSecrets()
		m.reconcile()
		m.testWays()
		if time.Since(looked) > 15*time.Second {
			m.lookForConflicts()
			m.tidyOutbox()
			looked = time.Now()
		}
		select {
		case <-m.ctx.Done():
			m.shutdown()
			return
		case <-m.kick:
		case <-tick.C:
		}
	}
}

func (m *Manager) shutdown() {
	m.visits.close()
	if m.sendsDevices() && homeEnds() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		m.releaseDevices(ctx)
		cancel()
	}
	m.mu.Lock()
	for _, l := range m.links {
		l.stop()
	}
	if m.proxy != nil {
		m.proxy.close()
	}
	if m.adapter != nil {
		m.adapter.close()
	}
	m.book.save()
	var wait []*conn
	for _, c := range m.conns {
		c.stop()
		wait = append(wait, c)
	}
	for _, c := range m.closing {
		wait = append(wait, c)
	}
	m.mu.Unlock()
	// Nodes try to upload their last log lines for up to five seconds. Nothing
	// that matters is lost by not waiting that long.
	deadline, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, c := range wait {
		select {
		case <-c.done:
		case <-deadline.Done():
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id := range m.wipe {
		os.RemoveAll(profileDir(m.dir, id))
	}
}

// needsRestart reports whether a running node must be replaced to apply p.
func needsRestart(old, p config.Profile) bool {
	return old.Hostname != p.Hostname || old.ControlURL != p.ControlURL || old.AcceptRoutes != p.AcceptRoutes
}

func (m *Manager) reconcile() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return
	}
	for id, c := range m.closing {
		select {
		case <-c.done:
			delete(m.closing, id)
		default:
		}
	}
	for id, c := range m.conns {
		p := m.cfg.Profile(id)
		if p == nil || !p.Enabled || m.wipe[id] || needsRestart(c.profile, *p) || c.failedFor(30*time.Second) {
			m.stopConnLocked(id)
		}
	}
	for id := range m.wipe {
		if m.conns[id] != nil || m.closing[id] != nil {
			continue
		}
		if err := os.RemoveAll(profileDir(m.dir, id)); err == nil {
			delete(m.wipe, id)
		}
	}
	saved := false
	if n := len(m.cfg.Invites); n > 0 {
		// An ended one stays visible for a day, so that its end is no surprise.
		m.cfg.Invites = slices.DeleteFunc(m.cfg.Invites, func(v config.Invite) bool { return time.Since(v.Expires) > 24*time.Hour })
		saved = len(m.cfg.Invites) != n
	}
	for i := range m.cfg.Bridges {
		if b := &m.cfg.Bridges[i]; b.Expires != nil && !time.Now().Before(*b.Expires) {
			b.Enabled, b.Expires, saved = false, nil, true
		}
	}
	for i := range m.cfg.Profiles {
		p := &m.cfg.Profiles[i]
		c := m.conns[p.ID]
		if c == nil {
			if p.Enabled && m.closing[p.ID] == nil && !m.wipe[p.ID] {
				m.conns[p.ID] = startConn(m.secrets.vault, m.dir, *p, m.authKeys[p.ID], m.routesLocked(p.ID), m.poke)
			}
			continue
		}
		c.setPrefs(m.routesLocked(p.ID), p.ExitNode)
		if st, ok := c.running(); ok {
			delete(m.authKeys, p.ID) // used; from now on the saved identity counts
			if s := suffixOf(st); s != "" {
				if !mayHold(&m.cfg, p.ID, s) {
					c.refuseNames(s)
					s = ""
				}
				if s != p.LastSuffix {
					p.LastSuffix, saved = s, true
				}
			}
		}
	}
	saved = m.learnWaysLocked() || saved
	if saved {
		m.saveConfigLocked(m.cfg)
	}
	m.reconcileLinksLocked()
	m.reconcileProxyLocked()
}

func (m *Manager) stopConnLocked(id string) {
	c := m.conns[id]
	if c == nil {
		return
	}
	for k, l := range m.links {
		if slices.Contains(l.conns, c) {
			l.stop()
			delete(m.links, k)
		}
	}
	c.stop()
	delete(m.conns, id)
	m.closing[id] = c
	go func() { <-c.done; m.poke() }()
}

func (m *Manager) routesLocked(id string) []netip.Prefix {
	var out []netip.Prefix
	for _, b := range m.cfg.Bridges {
		if b.Enabled && b.Kind == config.BridgeSubnet && b.From == id {
			for _, s := range b.Subnets {
				if p, err := netip.ParsePrefix(s); err == nil {
					out = append(out, p)
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b netip.Prefix) int { return cmp.Compare(a.String(), b.String()) })
	return out
}

// link is a running bridge or local port.
type link struct {
	sig     string // changes when the link has to be rebuilt
	conns   []*conn
	cancel  context.CancelFunc
	closers []func()
	cnt     *counters
	err     error // why it could not start; retried
}

func (l *link) stop() {
	l.cancel()
	for _, f := range l.closers {
		f() // synchronous, so that the port is free for a replacement
	}
}

func (m *Manager) reconcileLinksLocked() {
	have := netsetup.Applied()
	if m.adapter != nil && (m.adapter.dead() || have.Addr == "") {
		// The administrator's helper has replaced or removed the adapter.
		m.adapter.close()
		m.adapter = nil
		m.adapterGen++
	}
	m.steerLocked(have)
	want := map[string]bool{}
	virtual := false // whether anything needs the adapter
	ensure := func(key, sig string, conns []*conn, start func(ctx context.Context, l *link) error) {
		want[key] = true
		old := m.links[key]
		if old != nil && old.err == nil && old.sig == sig && slices.Equal(old.conns, conns) {
			return
		}
		cnt := &counters{}
		if old != nil {
			old.stop()
			cnt = old.cnt
		}
		ctx, cancel := context.WithCancel(m.ctx)
		l := &link{sig: sig, conns: conns, cancel: cancel, cnt: cnt}
		if l.err = start(ctx, l); l.err != nil {
			l.stop()
			l.closers = nil
		}
		m.links[key] = l
	}
	for _, b := range m.cfg.Bridges {
		from, to := m.conns[b.From], m.conns[b.To]
		if !b.Enabled {
			continue
		}
		var conns []*conn
		var ips []netip.Addr // where the bridge listens
		var target dialer
		reserve, _, reserved := reserveIn(&m.cfg, b.To, b.TargetHost)
		if s, ok := systemSide(b.To, m.cfg.Settings.ProxyPort); ok {
			target = side{m, b.To, b.From, s}
		} else if to != nil {
			target = side{m, b.To, b.From, to}
			if !reserved { // else its connections must survive this network
				conns = append(conns, to)
			}
		} else if reserved {
			target = side{m, b.To, b.From, nil}
		} else {
			continue
		}
		if reserved && !m.anyWayLocked(reserve, b.From) {
			continue
		}
		sys, fromSystem := systemSide(b.From, 0)
		if fromSystem {
			ips = sys.listenIPs()
		} else if from != nil {
			if st, ok := from.running(); ok {
				ips, conns = st.TailscaleIPs, append(conns, from)
			}
		}
		if len(ips) == 0 || !permitted(b, m.cfg, have) {
			continue
		}
		toIface, _ := config.SystemInterface(b.To) // a VPN can get another adapter
		sig := fmt.Sprint(b.Kind, b.From, b.To, toIface, b.Proto, b.ListenPort, b.TargetHost, b.TargetPort, b.More, b.Subnets, ips, m.cfg.Settings.ProxyPort, b.VirtualIP, b.Allow, m.adapterGen, to != nil)
		virtual = virtual || fromSystem && b.Kind != config.BridgePort
		ensure("b:"+b.ID, sig, conns, func(ctx context.Context, l *link) error {
			l.cnt.gate = m.gateLocked(b.ID)
			l.cnt.gate.set(bridgeGate(b, from))
			if fromSystem && b.Kind != config.BridgePort {
				return m.startVirtual(ctx, l, b, sys, target)
			}
			if fromSystem {
				for _, p := range b.Ports() {
					port := p.Listen
					if netsetup.NeedsRedirect(port) {
						port = redirect(b, port).To
					}
					if err := sys.listen(ctx, l, b.Proto, port, func(ctx context.Context) (net.Conn, error) {
						return target.dial(ctx, b.Proto, b.TargetHost, p.Target)
					}); err != nil {
						return err
					}
				}
				return nil
			}
			return startBridge(ctx, l, b, from, target, ips)
		})
	}
	if m.cfg.Settings.AllApps && allAppsPermitted(m.cfg, have) {
		virtual = true
		ensure("all", fmt.Sprint(m.cfg.Settings.PoolNet, m.adapterGen), nil, m.startAllApps)
	}
	for _, f := range m.cfg.Forwards {
		if !f.Enabled {
			continue
		}
		c := m.conns[f.Profile]
		sys, isSystem := systemSide(f.Profile, 0)
		var conns []*conn
		target := side{m: m, net: f.Profile}
		if isSystem {
			target.direct = through{m, f.Profile}
		} else if c != nil {
			target.direct = c
		}
		if r, _, ok := reserveIn(&m.cfg, f.Profile, f.TargetHost); ok {
			if !m.anyWayLocked(r, "") {
				continue
			}
		} else if isSystem {
			if !sys.ready() {
				continue
			}
		} else if c == nil {
			continue
		} else if _, ok := c.running(); !ok {
			continue
		} else {
			conns = append(conns, c)
		}
		sig := fmt.Sprint(f.Proto, f.ListenHost, f.ListenPort, f.TargetHost, f.TargetPort, c != nil)
		ensure("f:"+f.ID, sig, conns, func(ctx context.Context, l *link) error {
			return startForward(ctx, l, f, target)
		})
	}
	for _, v := range m.cfg.Invites {
		m.ensureInviteLocked(v, ensure)
	}
	m.ensureComputersLocked(ensure)
	for k, l := range m.links {
		if !want[k] {
			l.stop()
			delete(m.links, k)
		}
	}
	if m.adapter != nil && !virtual {
		// Without the app the adapter has no carrier, and the system stops
		// using its routes and names.
		m.adapter.close()
		m.adapter = nil
		m.adapterGen++
	}
	m.reconcileBookLocked()
}

func (l *link) own(c io.Closer) { l.closers = append(l.closers, func() { c.Close() }) }

// dialer is the side of a bridge that connections go to.
type dialer interface {
	dial(ctx context.Context, network, host string, port uint16) (net.Conn, error)
}

// startBridge starts a bridge that listens in a Tailscale network.
func startBridge(ctx context.Context, l *link, b config.Bridge, from *conn, to dialer, ips []netip.Addr) error {
	switch b.Kind {
	case config.BridgePort:
		for _, p := range b.Ports() {
			dial := func(ctx context.Context) (net.Conn, error) {
				return to.dial(ctx, b.Proto, b.TargetHost, p.Target)
			}
			if b.Proto == "tcp" {
				ln, err := from.srv.Listen("tcp", fmt.Sprintf(":%d", p.Listen))
				if err != nil {
					return err
				}
				l.own(ln)
				go serveTCP(ctx, ln, dial, l.cnt)
				continue
			}
			for _, ip := range ips {
				pc, err := from.srv.ListenPacket("udp", netip.AddrPortFrom(ip, p.Listen).String())
				if err != nil {
					return err
				}
				l.own(pc)
				go serveUDP(ctx, pc, dial, l.cnt)
			}
		}
		return nil

	case config.BridgeDevice, config.BridgeSubnet:
		var nets []netip.Prefix
		for _, s := range b.Subnets {
			p, err := netip.ParsePrefix(s)
			if err != nil {
				return err
			}
			nets = append(nets, p)
		}
		l.closers = append(l.closers, from.srv.RegisterFallbackTCPHandler(func(src, dst netip.AddrPort) (func(net.Conn), bool) {
			host := b.TargetHost
			if b.Kind == config.BridgeDevice {
				if !slices.Contains(ips, dst.Addr()) {
					return nil, false
				}
			} else {
				if !slices.ContainsFunc(nets, func(p netip.Prefix) bool { return p.Contains(dst.Addr()) }) {
					return nil, false
				}
				host = dst.Addr().String()
			}
			return func(c net.Conn) {
				relayTCP(ctx, c, func(ctx context.Context) (net.Conn, error) {
					return to.dial(ctx, "tcp", host, dst.Port())
				}, l.cnt)
			}, true
		}))
		if b.Kind == config.BridgeSubnet {
			l.closers = append(l.closers, from.addEcho(&echoRule{nets: nets, gate: l.cnt.gate, ctx: ctx, ping: pinger(to)}))
		}
		return nil
	}
	return errors.New("unknown bridge kind")
}

func startForward(ctx context.Context, l *link, f config.Forward, to dialer) error {
	dial := func(ctx context.Context) (net.Conn, error) {
		return to.dial(ctx, f.Proto, f.TargetHost, f.TargetPort)
	}
	addr := net.JoinHostPort(f.ListenHost, fmt.Sprint(f.ListenPort))
	if f.Proto == "udp" {
		pc, err := net.ListenPacket("udp", addr)
		if err != nil {
			return err
		}
		l.own(pc)
		go serveUDP(ctx, pc, dial, l.cnt)
		return nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	l.own(ln)
	go serveTCP(ctx, ln, dial, l.cnt)
	return nil
}

func (m *Manager) reconcileProxyLocked() {
	s := m.cfg.Settings
	if m.proxy != nil && (!s.ProxyEnabled || m.proxy.port != s.ProxyPort) {
		m.proxy.close()
		m.proxy = nil
	}
	m.proxyErr = ""
	if s.ProxyEnabled && m.proxy == nil {
		p, err := startProxy(m, s.ProxyPort)
		if err != nil {
			m.proxyErr = err.Error()
			return
		}
		m.proxy = p
	}
}

// Config returns a copy of the configuration.
func (m *Manager) Config() config.Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg.Clone()
}

// RecoverySeen forgets that the settings could not be read.
func (m *Manager) RecoverySeen() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recovery = nil
}

// Update changes the configuration, validates and saves it, and applies it.
func (m *Manager) Update(f func(c *config.Config) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.cfg.Clone()
	if err := f(&next); err != nil {
		return err
	}
	if err := next.Validate(); err != nil {
		return err
	}
	if err := assignVirtual(&next, m.cfg); err != nil {
		return err
	}
	if err := m.saveConfigLocked(next); err != nil {
		return err
	}
	for i := range next.Profiles {
		p := &next.Profiles[i]
		// An identity belongs to one server and is useless on another.
		if old := m.cfg.Profile(p.ID); old != nil && old.ControlURL != p.ControlURL {
			m.wipe[p.ID] = true
			p.LastSuffix = ""
		}
	}
	m.cfg = next
	m.poke()
	return nil
}

// SetAuthKey gives a network a key for its next login.
func (m *Manager) SetAuthKey(id, key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.authKeys[id] = key
	if c := m.conns[id]; c != nil {
		if _, ok := c.running(); !ok {
			m.stopConnLocked(id) // starts again with the key
		}
	}
	m.poke()
}

func (m *Manager) conn(id string) *conn {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.conns[id]
}

// logoutNode tells the server to drop this node, if it can be reached.
func (m *Manager) logoutNode(ctx context.Context, id string) error {
	c := m.conn(id)
	if c == nil {
		return ErrOffline
	}
	if st, _ := c.snapshot(); st == nil || !st.HaveNodeKey {
		return nil
	}
	lc, err := c.srv.LocalClient()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return lc.Logout(ctx)
}

// Logout disconnects a network and forgets its saved identity.
func (m *Manager) Logout(ctx context.Context, id string) error {
	if p := m.Config(); p.Profile(id) == nil {
		return &config.Error{Code: "unknown_network"}
	}
	m.logoutNode(ctx, id) // best effort: the identity is deleted here either way
	return m.Update(func(c *config.Config) error {
		p := c.Profile(id)
		if p == nil {
			return &config.Error{Code: "unknown_network"}
		}
		p.Enabled = false
		m.wipe[id] = true
		return nil
	})
}

// RemoveProfile deletes a network with its identity, bridges and local ports.
func (m *Manager) RemoveProfile(ctx context.Context, id string) error {
	if p := m.Config(); p.Profile(id) == nil {
		return &config.Error{Code: "unknown_network"}
	}
	m.logoutNode(ctx, id)
	return m.Update(func(c *config.Config) error {
		c.Profiles = slices.DeleteFunc(c.Profiles, func(p config.Profile) bool { return p.ID == id })
		c.Bridges = slices.DeleteFunc(c.Bridges, func(b config.Bridge) bool { return b.From == id || b.To == id })
		c.Forwards = slices.DeleteFunc(c.Forwards, func(f config.Forward) bool { return f.Profile == id })
		c.DropNetwork(id)
		m.wipe[id] = true
		delete(m.authKeys, id)
		return nil
	})
}

// Logs returns recent log lines of a network.
func (m *Manager) Logs(id string) []string {
	if c := m.conn(id); c != nil {
		return c.logLines()
	}
	return nil
}

// PingResult says how a device is reached.
type PingResult struct {
	LatencyMS float64 `json:"latencyMs"`
	Direct    bool    `json:"direct"`
	Via       string  `json:"via"`
}

// Ping measures the path to a device.
func (m *Manager) Ping(ctx context.Context, id, ip string) (PingResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if sys, ok := systemSide(id, 0); ok {
		ips, err := through{m, id}.lookup(ctx, sys.iface, ip)
		if err != nil {
			return PingResult{}, err
		}
		ms, err := sys.ping(ctx, ips[0])
		return PingResult{LatencyMS: ms, Direct: true}, err
	}
	c := m.conn(id)
	if c == nil {
		return PingResult{}, ErrOffline
	}
	addr, err := c.resolve(ctx, ip)
	if err != nil {
		return PingResult{}, err
	}
	r, err := c.ping(ctx, addr)
	if err != nil {
		return PingResult{}, err
	}
	if r.Err != "" {
		return PingResult{}, errors.New(r.Err)
	}
	return PingResult{
		LatencyMS: r.LatencySeconds * 1000,
		Direct:    r.Endpoint != "",
		Via:       cmp.Or(r.Endpoint, r.PeerRelay, r.DERPRegionCode),
	}, nil
}

// Dial opens an address in whichever network owns it. It is what the local
// proxy uses.
func (m *Manager) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, err := net.LookupPort(network, portStr)
	if err != nil {
		return nil, err
	}
	if s, ok := m.site(host); ok {
		return m.dialSite(ctx, s, network, host, uint16(port))
	}
	cfg := m.Config()
	if r, first, ok := reserveNamed(&cfg, host); ok {
		return m.dialReserve(ctx, r, first, "", network, uint16(port))
	}
	c, host, err := m.route(host)
	if err != nil {
		return nil, err
	}
	if c != nil {
		if r, first, ok := reserveIn(&cfg, c.profile.ID, host); ok {
			return m.dialReserve(ctx, r, first, "", network, uint16(port))
		}
	}
	if c == nil {
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
	return c.dial(ctx, network, host, uint16(port))
}

// site finds what the user has chosen for host.
func (m *Manager) site(host string) (config.Site, bool) {
	host = normalizeHost(host)
	if ip, err := netip.ParseAddr(host); err == nil {
		host = ip.Unmap().String()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var best config.Site
	for _, s := range m.cfg.Sites {
		if s.Enabled && s.Match(host) && len(s.Host) > len(best.Host) {
			best = s
		}
	}
	return best, best.Host != ""
}

// AliasZone is the made-up domain of "<device>.<alias>.tsm" names, which pick
// a network explicitly.
const AliasZone = "tsm"

// route picks the network for host. A nil conn means a direct connection.
func (m *Manager) route(host string) (*conn, string, error) {
	host = normalizeHost(host)
	m.mu.Lock()
	cfg := m.cfg.Clone()
	conns := make([]*conn, len(cfg.Profiles))
	for i, p := range cfg.Profiles {
		conns[i] = m.conns[p.ID]
	}
	m.mu.Unlock()

	if rest, ok := strings.CutSuffix(host, "."+AliasZone); ok {
		i := strings.LastIndexByte(rest, '.')
		if i <= 0 {
			return nil, "", fmt.Errorf("%s: %w", host, ErrNotInNetwork)
		}
		for j, p := range cfg.Profiles {
			if p.Alias == rest[i+1:] {
				if conns[j] == nil {
					return nil, "", fmt.Errorf("%s: %w", p.Name, ErrOffline)
				}
				return conns[j], rest[:i], nil
			}
		}
		return nil, "", fmt.Errorf("%s: %w", host, ErrNotInNetwork)
	}

	ip, ipErr := netip.ParseAddr(host)
	ip = ip.Unmap()
	var best *conn
	bestBits := -1
	for i, c := range conns {
		if c == nil {
			continue
		}
		st, ok := c.running()
		if !ok {
			continue
		}
		if ipErr == nil {
			// The most specific route wins, then the order of the list.
			if p, bits := ownerOf(st, ip, c.profile.AcceptRoutes); p != nil && bits > bestBits && (ownsIP(ip) || !slices.Contains(p.TailscaleIPs, ip)) {
				best, bestBits = c, bits
			}
		} else if _, ok := lookupPeer(st, host); ok && (!strings.Contains(host, ".") || speaksFor(cfg.Profiles[i], host)) {
			return c, host, nil
		}
	}
	if best != nil {
		return best, host, nil
	}
	for i, p := range cfg.Profiles {
		if p.LastSuffix == "" || !strings.HasSuffix(host, "."+p.LastSuffix) {
			continue
		}
		if conns[i] != nil {
			if _, ok := conns[i].running(); ok {
				return nil, "", fmt.Errorf("%s: %w", host, ErrNotInNetwork)
			}
		}
		return nil, "", fmt.Errorf("%s: %w", p.Name, ErrOffline)
	}
	if !cfg.Settings.AllowDirect {
		return nil, "", fmt.Errorf("%s: %w", host, ErrNotInNetwork)
	}
	return nil, host, nil
}

// Peer is a device as the UI shows it.
type Peer struct {
	Name   string   `json:"name"`
	DNS    string   `json:"dns"`
	IPs    []string `json:"ips"`
	OS     string   `json:"os"`
	Online bool     `json:"online"`
	Direct bool     `json:"direct"`
	Routes []string `json:"routes"`
	ID     string   `json:"id"`
	Exit   bool     `json:"exit"`           // can be an exit node
	Addr   string   `json:"addr,omitempty"` // for AllApps
	User   string   `json:"user"`
	Files  bool     `json:"files"`          // takes files directly
	Idle   bool     `json:"idle,omitempty"` // not connected until something needs it, so nobody knows if it is on

	at netip.Addr // in a network such as Wi-Fi, if it is reached directly there
}

// ProfileState is a network with its live status.
type ProfileState struct {
	config.Profile
	// State is off, starting, stopping, login, approval, on or error.
	State string `json:"state"`
	// Offline means that State is on, but the server is out of reach.
	Offline bool       `json:"offline,omitempty"`
	AuthURL string     `json:"authURL,omitempty"`
	Error   string     `json:"error,omitempty"`
	Tailnet string     `json:"tailnet,omitempty"`
	User    string     `json:"user,omitempty"`
	Self    string     `json:"self,omitempty"`
	IPs     []string   `json:"ips"`
	Health  []string   `json:"health"`
	KeyEnds *time.Time `json:"keyEnds,omitempty"`
	Peers   []Peer     `json:"peers"`
	// In and Out are the speed now in bytes per second, zero if it is small.
	In  int64 `json:"in"`
	Out int64 `json:"out"`
}

// LinkState is the live status of a bridge or a local port.
type LinkState struct {
	// State is off, waiting, on, permit, approval, noroute or error.
	State   string `json:"state"`
	Error   string `json:"error,omitempty"`
	ErrCode string `json:"errCode,omitempty"` // translated by the UI, with Error as the detail
	LastErr string `json:"lastErr,omitempty"`
	Total   int64  `json:"total"`
	Bytes   int64  `json:"bytes"`
	Active  int64  `json:"active"`
}

// BridgeState is a bridge with its live status.
type BridgeState struct {
	config.Bridge
	LinkState
}

// ForwardState is a local port with its live status.
type ForwardState struct {
	config.Forward
	LinkState
}

// NetState is what the administrator has to set up for some bridges.
type NetState struct {
	Supported bool          `json:"supported"`
	Pending   bool          `json:"pending"` // Plan is not in effect yet
	Plan      netsetup.Plan `json:"plan"`
}

// State is everything the UI needs.
type State struct {
	Profiles []ProfileState `json:"profiles"`
	System   []SystemNet    `json:"system"`
	Bridges  []BridgeState  `json:"bridges"`
	Forwards []ForwardState `json:"forwards"`
	Sites    []config.Site  `json:"sites"`
	Modes    []config.Mode  `json:"modes"`
	Reserves []ReserveState `json:"reserves"`
	// Conflicts are address ranges that several networks claim.
	Conflicts []Conflict     `json:"conflicts"`
	Programs  []ProgramState `json:"programs"`
	Invites   []InviteState  `json:"invites"`
	Secrets   Secrets        `json:"secrets"`
	Computers ComputersState `json:"computers"`
	// Devices are those that the user has added, and Nearby those that the
	// computer has seen in its own networks.
	Devices []config.Device `json:"devices"`
	Pins    []config.Pin    `json:"pins"`
	// Watches are the things that have to open.
	Watches []WatchState `json:"watches"`
	// Files are those that were sent or have arrived since the start.
	Files    []Transfer `json:"files"`
	FilesDir string     `json:"filesDir"`
	Nearby   []Nearby   `json:"nearby"`
	// Hardware has the hardware addresses of devices in VPNs, where they can be
	// known: by the ID of a peer, or by the network and the address in it.
	Hardware map[string]string `json:"hardware"`
	// Routers are those that the user has added, to pause the internet of
	// devices.
	Routers []RouterState `json:"routers"`
	// Visits tells about the list of sites that devices at home open.
	Visits VisitsState `json:"visits"`
	// VPNNames are the names of VPNs that the settings mention, by ID.
	VPNNames map[string]string `json:"vpnNames"`
	// Users are the remembered names for remote access.
	Users    map[string]string `json:"users"`
	AllApps  AllAppsState      `json:"allApps"`
	Settings config.Settings   `json:"settings"`
	// PAC changes whenever the proxy's auto-configuration file does.
	PAC      string `json:"pac"`
	ProxyErr string `json:"proxyErr,omitempty"`
	DataDir  string `json:"dataDir"`
	// Recovery is set while the user has not seen that settings were lost.
	Recovery *config.Recovery `json:"recovery,omitempty"`
	Net      NetState         `json:"net"`
	Exe      string           `json:"exe"`
	Version  string           `json:"version"`
	// UpdatedFrom is the version that ran here before this one, until the user
	// has seen what is new. It is "?" if that one did not leave its number.
	UpdatedFrom string `json:"updatedFrom,omitempty"`
}

// State returns a snapshot for the UI.
func (m *Manager) State() State {
	exe, _ := os.Executable()
	system, reserves, nearby, filesDir, routers, watching := systemNets(), m.Reserves(), m.nearby.list(), m.FilesDir(), m.routers.states(), m.watchStates()
	seen := m.visitsState()
	hardware := m.nearby.virtual()
	m.tellOfficial(system)
	for i := range system {
		system[i].In, system[i].Out = m.stats.speedOf("i:" + system[i].Name)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg := m.cfg.Clone()
	s := State{
		Exe: exe, Version: Version, System: system,
		Profiles: []ProfileState{}, Bridges: []BridgeState{}, Forwards: []ForwardState{},
		Sites: cfg.Sites, Modes: cfg.Modes, Reserves: reserves, Conflicts: m.conflictsLocked(), Programs: m.programsLocked(), Invites: m.invitesLocked(), Computers: m.computersLocked(), Users: cfg.Users, PAC: m.pacVersionLocked(),
		Devices: cfg.Devices, Pins: cfg.Pins, Watches: watching, Files: m.files.all(), FilesDir: filesDir, Nearby: nearby, Routers: routers, Visits: seen, VPNNames: m.vpnNames,
		Settings: m.cfg.Settings, ProxyErr: m.proxyErr, DataDir: m.dir, Recovery: m.recovery, UpdatedFrom: m.news, Secrets: m.secretsState(),
	}
	have, want := netsetup.Applied(), Plan(m.dir, m.cfg)
	s.AllApps = m.allAppsStateLocked(have)
	s.Net = NetState{netsetup.Supported(), !(want.Empty() && have.Empty()) && !want.Equal(have), want}
	for _, p := range m.cfg.Profiles {
		s.Profiles = append(s.Profiles, m.profileStateLocked(p))
	}
	s.Hardware = m.hardwareLocked(hardware, &s)
	for _, b := range m.cfg.Bridges {
		needs := []string{b.From, b.To}
		if r, _, ok := reserveIn(&m.cfg, b.To, b.TargetHost); ok && m.anyWayLocked(r, b.From) {
			needs = needs[:1]
		}
		ls := m.linkStateLocked("b:"+b.ID, b.Enabled, needs...)
		if _, sys := config.SystemInterface(b.From); sys {
			if b.Enabled && !permitted(b, m.cfg, have) {
				ls = LinkState{State: "permit"}
			}
		} else if ls.State == "on" && b.Kind == config.BridgeSubnet {
			ls.State = m.subnetStateLocked(b)
		}
		s.Bridges = append(s.Bridges, BridgeState{b, ls})
	}
	for _, f := range m.cfg.Forwards {
		needs := []string{f.Profile}
		if r, _, ok := reserveIn(&m.cfg, f.Profile, f.TargetHost); ok && m.anyWayLocked(r, "") {
			needs = nil
		}
		s.Forwards = append(s.Forwards, ForwardState{f, m.linkStateLocked("f:"+f.ID, f.Enabled, needs...)})
	}
	return s
}

func (m *Manager) linkStateLocked(key string, enabled bool, profiles ...string) LinkState {
	if !enabled {
		return LinkState{State: "off"}
	}
	l := m.links[key]
	if l == nil {
		return LinkState{State: "waiting"}
	}
	s := LinkState{
		State: "on", LastErr: l.cnt.err(),
		Active: l.cnt.active.Load(), Total: l.cnt.total.Load(),
		Bytes: l.cnt.toPeer.Load() + l.cnt.toTarget.Load(),
	}
	if l.err != nil {
		s.State, s.Error = "error", l.err.Error()
		var ce *config.Error
		if errors.As(l.err, &ce) {
			s.ErrCode, s.Error = ce.Code, ce.Detail
		}
		return s
	}
	for _, id := range profiles {
		if sys, ok := systemSide(id, 0); ok {
			if !sys.ready() {
				s.State = "waiting"
			}
			continue
		}
		c := m.conns[id]
		if c == nil {
			s.State = "waiting"
		} else if _, ok := c.running(); !ok {
			s.State = "waiting"
		}
	}
	return s
}

// subnetStateLocked checks both ends of a subnet bridge: the route must be
// approved in From and reachable in To.
func (m *Manager) subnetStateLocked(b config.Bridge) string {
	from, _ := m.conns[b.From].running()
	reaches := func(ip netip.Addr) bool {
		to := m.conns[b.To]
		st, _ := to.running()
		if st == nil {
			return false
		}
		owner, _ := ownerOf(st, ip, to.profile.AcceptRoutes)
		return owner != nil
	}
	if sys, ok := systemSide(b.To, 0); ok {
		reaches = func(ip netip.Addr) bool { return sys.reaches(ip.Next()) }
	}
	for _, s := range b.Subnets {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return "error"
		}
		if from == nil || from.Self == nil || from.Self.AllowedIPs == nil || !slices.Contains(from.Self.AllowedIPs.AsSlice(), p) {
			return "approval"
		}
		if !reaches(p.Addr()) {
			return "noroute"
		}
	}
	return "on"
}

func (m *Manager) profileStateLocked(p config.Profile) ProfileState {
	s := ProfileState{Profile: p, State: "off", IPs: []string{}, Health: []string{}, Peers: []Peer{}}
	c := m.conns[p.ID]
	if c == nil {
		if m.closing[p.ID] != nil {
			s.State = "stopping"
		} else if p.Enabled {
			s.State = "starting"
		}
		return s
	}
	st, err := c.snapshot()
	if err != nil {
		s.State, s.Error = "error", err.Error()
		return s
	}
	s.State = "starting"
	if st == nil {
		return s
	}
	switch st.BackendState {
	case ipn.NeedsLogin.String():
		if st.AuthURL != "" {
			s.State, s.AuthURL = "login", st.AuthURL
		}
	case ipn.NeedsMachineAuth.String():
		s.State = "approval"
	case ipn.Running.String():
		s.State = "on"
	}
	for _, ip := range st.TailscaleIPs {
		s.IPs = append(s.IPs, ip.String())
	}
	if s.State != "on" {
		s.Health = append(s.Health, st.Health...)
		return s
	}
	s.Offline = c.offline()
	s.In, s.Out = m.stats.speedOf("n:" + p.ID)
	if st.CurrentTailnet != nil {
		s.Tailnet = st.CurrentTailnet.Name
	}
	if st.Self != nil {
		s.Self = normalizeHost(st.Self.DNSName)
		s.User = st.User[st.Self.UserID].LoginName
		s.KeyEnds = st.Self.KeyExpiry
	}
	s.Peers = peersOf(st)
	for i := range s.Peers {
		if ip, ok := m.book.find(target{Net: p.ID, Node: s.Peers[i].ID}); ok {
			s.Peers[i].Addr = ip.String()
		}
	}
	return s
}

func peerOf(st *ipnstate.Status, ps *ipnstate.PeerStatus) Peer {
	dns := normalizeHost(ps.DNSName)
	name, _, _ := strings.Cut(dns, ".")
	p := Peer{
		Name: cmp.Or(name, ps.HostName, ps.TailscaleIPs[0].String()), DNS: dns, OS: ps.OS, Online: ps.Online,
		Direct: ps.CurAddr != "", ID: string(ps.ID), Exit: ps.ExitNodeOption,
		User: st.User[ps.UserID].LoginName, IPs: []string{}, Routes: []string{},
		Files: takesFiles(st, ps), at: lanAddr(ps.CurAddr),
	}
	for _, ip := range ps.TailscaleIPs {
		p.IPs = append(p.IPs, ip.String())
	}
	if ps.PrimaryRoutes != nil {
		for _, r := range ps.PrimaryRoutes.All() {
			p.Routes = append(p.Routes, r.String())
		}
	}
	return p
}
