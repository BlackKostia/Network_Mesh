package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"tailscale.com/ipn/ipnstate"

	"network-mesh/internal/config"
)

// A reserve is a device that several networks lead to. Every connection to it,
// wherever it comes from, takes the best way that works: a bridge, a local
// port, the proxy and the names for all programs share this code.

const (
	// headStart is how long the preferred way may take before the next one is
	// tried as well. A relayed first connection can need two seconds.
	headStart = 2500 * time.Millisecond
	// A way that failed is passed over until it answers again. It is tested
	// this often, but only if a port is known that ought to answer.
	retryWay = 15 * time.Second
)

// wayHealth is what connections have shown about a way.
type wayHealth struct {
	bad    bool
	err    string
	tested time.Time
	busy   bool
}

// reserves holds that for all ways. It has its own lock, because connections
// report here at any time.
type reserves struct {
	mu   sync.Mutex
	ways map[string]*wayHealth // by wayKey
	port map[string]uint16     // by reserve ID: a TCP port that has answered
}

func wayKey(id string, w config.Way) string { return id + " " + w.Net + " " + w.Host }

func (r *reserves) get(key string) *wayHealth {
	if r.ways == nil {
		r.ways, r.port = map[string]*wayHealth{}, map[string]uint16{}
	}
	h := r.ways[key]
	if h == nil {
		h = &wayHealth{}
		r.ways[key] = h
	}
	return h
}

func (r *reserves) report(key string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := r.get(key)
	h.bad, h.err, h.tested = err != nil, "", time.Now()
	if err != nil {
		h.err = err.Error()
	}
}

func (r *reserves) bad(key string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := r.get(key)
	return h.err, h.bad
}

var errSlow = errors.New("no answer in time")

// refused means that the device is there, but nothing listens on the port.
// Another way may still lead to a different device, but this one works.
func refused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || err != nil && strings.Contains(err.Error(), "refused")
}

// knownAs collects how a network calls a device.
func knownAs(st *ipnstate.Status, host string) []string {
	ip, err := netip.ParseAddr(host)
	if err != nil {
		var ok bool
		if ip, ok = lookupPeer(st, host); !ok {
			return nil
		}
	}
	for _, p := range st.Peer {
		if !slices.Contains(p.TailscaleIPs, ip) {
			continue
		}
		out := []string{config.AllowNode + string(p.ID)}
		if fqdn := normalizeHost(p.DNSName); fqdn != "" {
			short, _, _ := strings.Cut(fqdn, ".")
			out = append(out, fqdn, short)
		}
		for _, ip := range p.TailscaleIPs {
			out = append(out, ip.String())
		}
		return out
	}
	return nil // an address behind a subnet router has no other names
}

// learnWaysLocked keeps the names of the devices, and says whether any changed.
func (m *Manager) learnWaysLocked() (changed bool) {
	for i := range m.cfg.Reserves {
		for j := range m.cfg.Reserves[i].Ways {
			w := &m.cfg.Reserves[i].Ways[j]
			c := m.conns[w.Net]
			if c == nil {
				continue
			}
			if st, ok := c.running(); ok {
				if k := knownAs(st, w.Host); k != nil && !slices.Equal(k, w.Known) {
					w.Known, changed = k, true
				}
			}
		}
	}
	return changed
}

// reserveIn finds the reserve that the device host of a network belongs to,
// and which of its ways that is.
func reserveIn(cfg *config.Config, network, host string) (config.Reserve, int, bool) {
	host = normalizeHost(host)
	for _, r := range cfg.Reserves {
		if !r.Enabled {
			continue
		}
		for i, w := range r.Ways {
			if w.Net == network && w.Is(host) {
				return r, i, true
			}
		}
	}
	return config.Reserve{}, 0, false
}

// reserveOfNode is reserveIn for the stable ID of a device.
func reserveOfNode(cfg *config.Config, network, id string) (config.Reserve, int, bool) {
	for _, r := range cfg.Reserves {
		if !r.Enabled {
			continue
		}
		for i, w := range r.Ways {
			if w.Net == network && slices.Contains(w.Known, config.AllowNode+id) {
				return r, i, true
			}
		}
	}
	return config.Reserve{}, 0, false
}

// reserveNamed finds the reserve that a host name means without saying in
// which network. first is the way that the name prefers.
func reserveNamed(cfg *config.Config, host string) (r config.Reserve, first int, ok bool) {
	host = normalizeHost(host)
	if rest, zone := strings.CutSuffix(host, "."+AliasZone); zone {
		i := strings.LastIndexByte(rest, '.')
		if i < 0 {
			for _, r := range cfg.Reserves {
				if r.Enabled && r.Name == rest {
					return r, 0, true
				}
			}
			return r, 0, false
		}
		for _, p := range cfg.Profiles {
			if p.Alias == rest[i+1:] {
				return reserveIn(cfg, p.ID, rest[:i])
			}
		}
		return r, 0, false
	}
	_, err := netip.ParseAddr(host)
	for _, r := range cfg.Reserves {
		if !r.Enabled {
			continue
		}
		if r.Name == host {
			return r, 0, true
		}
		for i, w := range r.Ways {
			_, sys := config.SystemInterface(w.Net)
			// The same address can be in several of our networks, so there it
			// needs the network too, see Dial.
			if (err != nil || sys) && w.Is(host) && (sys || strings.Contains(host, ".") && meant(cfg, w, host)) {
				return r, i, true
			}
		}
	}
	return r, 0, false
}

// meant reports whether a full name leads to w without its network being named:
// the user has written it there, or the network may use it.
func meant(cfg *config.Config, w config.Way, host string) bool {
	p := cfg.Profile(w.Net)
	return host == normalizeHost(w.Host) || p != nil && speaksFor(*p, host)
}

// wayReady reports whether a way could work as far as its network knows.
func (m *Manager) wayReady(w config.Way) (string, bool) {
	if sys, ok := systemSide(w.Net, 0); ok {
		ip, err := netip.ParseAddr(w.Host)
		if !sys.ready() || err == nil && !sys.reaches(ip) {
			return "off", false
		}
		return "", true
	}
	c := m.conn(w.Net)
	if c == nil {
		return "off", false
	}
	st, ok := c.running()
	if !ok {
		return "off", false
	}
	ip, err := netip.ParseAddr(w.Host)
	if err != nil {
		if ip, ok = lookupPeer(st, w.Host); !ok {
			return "", true // perhaps a name that only the network's DNS knows
		}
	}
	p, _ := ownerOf(st, ip.Unmap(), c.profile.AcceptRoutes)
	if p == nil {
		return "missing", false
	}
	if !p.Online {
		return "offline", false
	}
	return "", true
}

// orderWays puts the ways that should work first. Otherwise the order stays,
// with the way that the user named in front.
func (m *Manager) orderWays(r config.Reserve, first int, skip string) []config.Way {
	type ranked struct {
		w    config.Way
		rank int
	}
	var list []ranked
	add := func(w config.Way) {
		if w.Net == skip { // a bridge must not lead back to where it starts
			return
		}
		rank := 0
		if _, ok := m.wayReady(w); !ok {
			rank = 2
		} else if _, bad := m.reserves.bad(wayKey(r.ID, w)); bad {
			rank = 1
		}
		list = append(list, ranked{w, rank})
	}
	if first < len(r.Ways) {
		add(r.Ways[first])
	}
	for i, w := range r.Ways {
		if i != first {
			add(w)
		}
	}
	slices.SortStableFunc(list, func(a, b ranked) int { return cmp.Compare(a.rank, b.rank) })
	out := make([]config.Way, len(list))
	for i, x := range list {
		out[i] = x.w
	}
	return out
}

func (m *Manager) dialWay(ctx context.Context, w config.Way, network string, port uint16) (net.Conn, error) {
	m.mu.Lock()
	proxyPort := m.cfg.Settings.ProxyPort
	c := m.conns[w.Net]
	m.mu.Unlock()
	if sys, ok := systemSide(w.Net, proxyPort); ok {
		return sys.dial(ctx, network, w.Host, port)
	}
	if c == nil {
		return nil, ErrOffline
	}
	return c.dial(ctx, network, w.Host, port)
}

// dialReserve connects over the first way that answers. The next way starts
// when the one before it has failed or is slow.
func (m *Manager) dialReserve(ctx context.Context, r config.Reserve, first int, skip, network string, port uint16) (net.Conn, error) {
	ways := m.orderWays(r, first, skip)
	if strings.HasPrefix(network, "udp") {
		// Nobody answers here, so only what is known about the ways counts.
		err := error(ErrOffline)
		for _, w := range ways {
			c, derr := m.dialWay(ctx, w, network, port)
			if derr == nil {
				return c, nil
			}
			err = derr
		}
		return nil, err
	}
	type result struct {
		i   int
		c   net.Conn
		err error
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan result)
	running, next := 0, 0
	start := func() {
		i := next
		next++
		running++
		go func() {
			c, err := m.dialWay(ctx, ways[i], network, port)
			done <- result{i, c, err}
		}()
	}
	// drain closes what connects after the race is over.
	drain := func(n int) {
		for range n {
			if r := <-done; r.c != nil {
				r.c.Close()
			}
		}
	}
	key := func(i int) string { return wayKey(r.ID, ways[i]) }
	failed := map[int]bool{}
	var firstErr error
	for running > 0 || next < len(ways) {
		if running == 0 {
			start()
		}
		var late <-chan time.Time
		if next < len(ways) {
			late = time.After(headStart)
		}
		select {
		case <-late:
			start()
		case <-ctx.Done():
			for i := range next {
				if !failed[i] {
					m.reserves.report(key(i), errSlow)
				}
			}
			go drain(running)
			return nil, cmp.Or(firstErr, ctx.Err())
		case x := <-done:
			running--
			if x.err == nil {
				m.reserves.report(key(x.i), nil)
				m.reserves.mu.Lock()
				m.reserves.port[r.ID] = port
				m.reserves.mu.Unlock()
				for i := range next {
					if i != x.i && !failed[i] {
						m.reserves.report(key(i), errSlow)
					}
				}
				go drain(running)
				return x.c, nil
			}
			failed[x.i] = true
			firstErr = cmp.Or(firstErr, x.err)
			if ctx.Err() == nil {
				if refused(x.err) {
					m.reserves.report(key(x.i), nil)
				} else {
					m.reserves.report(key(x.i), x.err)
				}
			}
		}
	}
	return nil, cmp.Or(firstErr, error(ErrOffline))
}

// side is where a bridge or a local port leads. It takes another way if the
// device has one.
type side struct {
	m      *Manager
	net    string
	skip   string // the network that a bridge starts in
	direct dialer // nil while the network is off
}

func (s side) dial(ctx context.Context, network, host string, port uint16) (net.Conn, error) {
	cfg := s.m.Config()
	if r, i, ok := reserveIn(&cfg, s.net, host); ok {
		return s.m.dialReserve(ctx, r, i, s.skip, network, port)
	}
	if s.direct == nil {
		return nil, ErrOffline
	}
	return s.direct.dial(ctx, network, host, port)
}

// anyWayLocked reports whether some way of a reserve has its network. The ways
// through skip do not count.
func (m *Manager) anyWayLocked(r config.Reserve, skip string) bool {
	return slices.ContainsFunc(r.Ways, func(w config.Way) bool {
		if w.Net == skip {
			return false
		}
		if sys, ok := systemSide(w.Net, 0); ok {
			return sys.ready()
		}
		c := m.conns[w.Net]
		if c == nil {
			return false
		}
		_, ok := c.running()
		return ok
	})
}

// dialSite opens a site through its network, or through the spare one that the
// user has chosen for it. It never goes any other way.
func (m *Manager) dialSite(ctx context.Context, s config.Site, network, host string, port uint16) (net.Conn, error) {
	nets := []string{s.Profile}
	key := func(id string) string { return "site " + s.ID + " " + id }
	if s.Backup != "" {
		nets = append(nets, s.Backup)
		m.reserves.mu.Lock()
		if h := m.reserves.get(key(s.Profile)); h.bad && time.Since(h.tested) < 2*retryWay {
			slices.Reverse(nets)
		}
		m.reserves.mu.Unlock()
	}
	var firstErr error
	for i, id := range nets {
		err := ErrOffline
		var c siteDialer
		if _, ok := config.SystemInterface(id); ok {
			c = through{m, id}
		} else if own := m.conn(id); own != nil {
			c = own
		}
		if c != nil {
			dctx, cancel := ctx, context.CancelFunc(func() {})
			if i+1 < len(nets) {
				dctx, cancel = context.WithTimeout(ctx, 6*time.Second)
			}
			var out net.Conn
			out, err = c.dialSite(dctx, network, normalizeHost(host), port)
			cancel()
			if err == nil {
				m.reserves.report(key(id), nil)
				return out, nil
			}
		}
		// A network that is off needs no pause: that costs no time to notice.
		if ctx.Err() == nil && !errors.Is(err, ErrOffline) {
			m.reserves.report(key(id), err)
		}
		if firstErr == nil {
			firstErr = err
			if errors.Is(err, ErrOffline) {
				firstErr = fmt.Errorf("%s: %w", m.nameOfNet(id), err)
			}
		}
	}
	return nil, firstErr
}

// testWays looks whether ways that have failed work again, so that connections
// return to the preferred one.
func (m *Manager) testWays() {
	cfg := m.Config()
	for _, r := range cfg.Reserves {
		if !r.Enabled {
			continue
		}
		for _, w := range r.Ways {
			key := wayKey(r.ID, w)
			_, ready := m.wayReady(w)
			m.reserves.mu.Lock()
			h, port := m.reserves.get(key), m.reserves.port[r.ID]
			due := h.bad && !h.busy && ready && time.Since(h.tested) > retryWay
			if due && port == 0 {
				h.bad = false // the next connection finds out
				due = false
			}
			h.busy = h.busy || due
			m.reserves.mu.Unlock()
			if !due {
				continue
			}
			go func() {
				ctx, cancel := context.WithTimeout(m.ctx, 8*time.Second)
				defer cancel()
				c, err := m.dialWay(ctx, w, "tcp", port)
				if err == nil {
					c.Close()
				} else if refused(err) {
					err = nil
				}
				m.reserves.report(key, err)
				m.reserves.mu.Lock()
				h.busy = false
				m.reserves.mu.Unlock()
			}()
		}
	}
}

// WayState is a way with what is known about it.
type WayState struct {
	config.Way
	// State is ok, off (its network), offline or missing (the device), or bad,
	// which means that connections have failed.
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

// ReserveState is a reserve with its live status.
type ReserveState struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Enabled bool       `json:"enabled"`
	Ways    []WayState `json:"ways"`
	// Active is the way that the next connection takes, or -1.
	Active int `json:"active"`
}

// Reserves returns all reserves with their status.
func (m *Manager) Reserves() []ReserveState {
	cfg := m.Config()
	out := []ReserveState{}
	for _, r := range cfg.Reserves {
		s := ReserveState{ID: r.ID, Name: r.Name, Enabled: r.Enabled, Active: -1}
		for i, w := range r.Ways {
			x := WayState{Way: w, State: "ok"}
			if why, ok := m.wayReady(w); !ok {
				x.State = why
			} else if why, bad := m.reserves.bad(wayKey(r.ID, w)); bad {
				x.State, x.Error = "bad", why
			} else if s.Active < 0 && r.Enabled {
				s.Active = i
			}
			s.Ways = append(s.Ways, x)
		}
		out = append(out, s)
	}
	return out
}

// pingReserve answers a ping to a reserve's own address.
func (m *Manager) pingReserve(ctx context.Context, r config.Reserve) error {
	for _, w := range m.orderWays(r, 0, "") {
		if _, ok := m.wayReady(w); !ok {
			continue
		}
		c := m.conn(w.Net)
		if c == nil {
			return nil // the system does not let ordinary programs ping
		}
		ip, err := c.resolve(ctx, w.Host)
		if err != nil {
			continue
		}
		res, err := c.ping(ctx, ip)
		if err == nil && res.Err == "" {
			return nil
		}
	}
	return fmt.Errorf("%s: %w", r.Name, ErrOffline)
}
