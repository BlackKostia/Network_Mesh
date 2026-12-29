package engine

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/net/tsaddr"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"

	"network-mesh/internal/config"
	"network-mesh/internal/tsclose"
	"network-mesh/internal/vault"
	"network-mesh/internal/vault/tsstate"
)

// ErrNotInNetwork means that an address does not belong to the network it was
// asked for. Such an address is never dialed, because the traffic would leave
// through the ordinary internet connection.
var ErrNotInNetwork = errors.New("address is not in this network")

// ErrOffline means that the network is not connected.
var ErrOffline = errors.New("network is not connected")

// ErrNoExitNode means that the chosen exit node is not available now.
var ErrNoExitNode = errors.New("exit node is not available")

const maxLogLines = 300

// offlineAfter spares the user the short breaks of a changing network.
const offlineAfter = 8 * time.Second

const (
	loginGrace = 10 * time.Second // for the login that a start begins itself
	loginRetry = 30 * time.Second
)

// conn is one running Tailscale node. It is never reused after stop: a
// reconnect makes a new conn.
type conn struct {
	profile config.Profile
	srv     *tsnet.Server
	cancel  context.CancelFunc
	done    chan struct{} // closed once the node has fully shut down
	changed func()        // called when the state, addresses or suffix change

	mu     sync.Mutex
	status *ipnstate.Status
	// statusAt is when status was read.
	statusAt time.Time
	store    *tsstate.Store
	err      error     // why it could not start
	failed   time.Time // when that was
	// silent is since when a connected node has no link to its server.
	silent  time.Time
	routes  []netip.Prefix // what bridges want advertised
	exit    string         // the exit node to use, or empty
	logs    []string
	refused string // the last suffix that refuseNames has reported

	// Traffic of all devices together, and what each counter showed. Only the
	// statistics use them.
	in, out int64
	moved   map[string][2]int64

	echoes []*echoRule // replaced, never changed
}

func startConn(v *vault.Vault, dir string, p config.Profile, authKey string, routes []netip.Prefix, changed func()) *conn {
	ctx, cancel := context.WithCancel(context.Background())
	c := &conn{
		profile: p, cancel: cancel, done: make(chan struct{}),
		changed: changed, routes: routes, exit: p.ExitNode,
	}
	c.srv = &tsnet.Server{
		Dir:        profileDir(dir, p.ID),
		Hostname:   p.Hostname,
		ControlURL: p.ControlURL,
		AuthKey:    authKey,
		UserLogf:   c.logf,
	}
	go c.run(ctx, v)
	return c
}

// identity is the store of the node's keys, or nil if there is none open.
func (c *conn) identity() *tsstate.Store {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.store
}

// waitsForKey reports whether the node could not start because its identity
// can't be opened.
func (c *conn) waitsForKey() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	var e *config.Error
	return errors.As(c.err, &e) && strings.HasPrefix(e.Code, "secret_")
}

func profileDir(dir, id string) string { return filepath.Join(dir, "networks", id) }

func (c *conn) stop() { c.cancel() }

func (c *conn) logf(format string, a ...any) {
	line := time.Now().Format("15:04:05 ") + strings.TrimSpace(fmt.Sprintf(format, a...))
	log.Printf("network %s: %s", c.profile.ID, line[len("15:04:05 "):])
	c.mu.Lock()
	defer c.mu.Unlock()
	c.logs = append(c.logs, line)
	if n := len(c.logs) - maxLogLines; n > 0 {
		c.logs = slices.Delete(c.logs, 0, n)
	}
}

// refuseNames says once in the log why full names do not lead here.
func (c *conn) refuseNames(suffix string) {
	c.mu.Lock()
	known := c.refused == suffix
	c.refused = suffix
	c.mu.Unlock()
	if !known {
		c.logf("names in %q are not used: they belong to another network or to the internet. Use <device>.%s.%s", suffix, c.profile.Alias, AliasZone)
	}
}

func (c *conn) logLines() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.logs)
}

func (c *conn) run(ctx context.Context, v *vault.Vault) {
	defer close(c.done)
	// Close must not run at the same time as Start, so one goroutine does both.
	defer tsclose.Close(c.srv)
	store, err := tsstate.Open(v, c.srv.Dir, c.profile.ID)
	if err == nil {
		c.mu.Lock()
		c.store = store
		c.mu.Unlock()
		c.srv.Store = store
		err = c.srv.Start()
	} else {
		err = secretError(err)
	}
	if err != nil {
		c.logf("start failed: %v", err)
		c.mu.Lock()
		c.err, c.failed = err, time.Now()
		c.mu.Unlock()
		c.changed()
		return
	}
	c.guardEcho()
	lc, err := c.srv.LocalClient()
	if err != nil {
		c.logf("local client: %v", err)
		return
	}
	var applied []netip.Prefix
	var appliedExit string
	havePrefs := false // tsnet resets preferences on every start
	var lastKey string
	// Start has just begun a login of its own when one is needed. A second one
	// next to it would register this computer twice, with two keys, so the
	// first request here waits a little.
	lastLogin := time.Now().Add(loginGrace - loginRetry)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		if want, exit := c.wantPrefs(); !havePrefs || exit != appliedExit || !slices.Equal(want, applied) {
			if err := c.applyPrefs(ctx, lc, want, exit); err == nil {
				applied, appliedExit, havePrefs = want, exit, true
			} else if ctx.Err() == nil {
				c.logf("setting preferences: %v", err)
			}
		}
		st, err := lc.Status(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			c.mu.Lock()
			c.status, c.statusAt = st, time.Now()
			if st.BackendState != ipn.Running.String() || st.Self == nil || st.Self.Online {
				c.silent = time.Time{}
			} else if c.silent.IsZero() {
				c.silent = time.Now()
			}
			c.mu.Unlock()
			// The server ends an unfinished login after a while, and an expired
			// key needs a new one. Either way ask for a fresh login page.
			if st.BackendState == ipn.NeedsLogin.String() && st.AuthURL == "" && time.Since(lastLogin) > loginRetry {
				lastLogin = time.Now()
				if err := lc.StartLoginInteractive(ctx); err != nil && ctx.Err() == nil {
					c.logf("login: %v", err)
				}
			}
			key := fmt.Sprint(st.BackendState, st.TailscaleIPs, suffixOf(st))
			if key != lastKey {
				lastKey = key
				c.logf("state: %s", st.BackendState)
				c.changed()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// setPrefs says what to advertise and which exit node to use. run applies it
// within a second.
func (c *conn) setPrefs(routes []netip.Prefix, exit string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.routes, c.exit = routes, exit
}

func (c *conn) wantPrefs() ([]netip.Prefix, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.routes), c.exit
}

func (c *conn) applyPrefs(ctx context.Context, lc *local.Client, routes []netip.Prefix, exit string) error {
	_, err := lc.EditPrefs(ctx, &ipn.MaskedPrefs{
		Prefs: ipn.Prefs{
			RouteAll: c.profile.AcceptRoutes, AdvertiseRoutes: routes,
			ExitNodeID: tailcfg.StableNodeID(exit),
		},
		ExitNodeIDSet:      true,
		ExitNodeIPSet:      true,
		RouteAllSet:        true,
		AdvertiseRoutesSet: true,
	})
	return err
}

func (c *conn) snapshot() (*ipnstate.Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status, c.err
}

// failedFor reports whether the node could not start that long ago, so that it
// is time to try again. The disk may have been full, for example.
func (c *conn) failedFor(d time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err != nil && time.Since(c.failed) > d
}

// offline reports whether the server has been out of reach for a while. The
// library still calls such a node running. Devices may answer all the same.
func (c *conn) offline() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.silent.IsZero() && time.Since(c.silent) > offlineAfter
}

// running returns the status if the node is connected.
func (c *conn) running() (*ipnstate.Status, bool) {
	st, _ := c.snapshot()
	return st, st != nil && st.BackendState == ipn.Running.String() && len(st.TailscaleIPs) > 0
}

func suffixOf(st *ipnstate.Status) string {
	if st == nil || st.CurrentTailnet == nil {
		return ""
	}
	return strings.ToLower(strings.Trim(st.CurrentTailnet.MagicDNSSuffix, "."))
}

func normalizeHost(h string) string {
	return strings.ToLower(strings.TrimSuffix(strings.Trim(h, "[]"), "."))
}

// ownerOf returns the peer that ip is routed to: the device itself or the
// subnet router with the most specific route.
func ownerOf(st *ipnstate.Status, ip netip.Addr, acceptRoutes bool) (peer *ipnstate.PeerStatus, bits int) {
	bits = -1
	for _, p := range st.Peer {
		if slices.Contains(p.TailscaleIPs, ip) {
			return p, 128
		}
		if !acceptRoutes || p.PrimaryRoutes == nil {
			continue
		}
		for _, r := range p.PrimaryRoutes.All() {
			// A default route is an exit node, which only dialSite uses.
			if r.Bits() > 0 && r.Contains(ip) && r.Bits() > bits {
				peer, bits = p, r.Bits()
			}
		}
	}
	return peer, bits
}

// lookupPeer finds a device by its MagicDNS name, full or short.
func lookupPeer(st *ipnstate.Status, host string) (netip.Addr, bool) {
	for _, p := range st.Peer {
		if len(p.TailscaleIPs) == 0 {
			continue
		}
		fqdn := normalizeHost(p.DNSName)
		short, _, _ := strings.Cut(fqdn, ".")
		// A device shared from another tailnet keeps its own suffix and is
		// only known by its full name.
		if fqdn != "" && (host == fqdn || host == short && strings.HasSuffix(fqdn, "."+suffixOf(st))) {
			return p.TailscaleIPs[0], true
		}
	}
	return netip.Addr{}, false
}

// resolve turns host into an address of this network.
func (c *conn) resolve(ctx context.Context, host string) (netip.Addr, error) {
	st, ok := c.running()
	if !ok {
		return netip.Addr{}, ErrOffline
	}
	host = normalizeHost(host)
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if p, _ := ownerOf(st, ip, c.profile.AcceptRoutes); p == nil {
			return netip.Addr{}, fmt.Errorf("%s: %w", host, ErrNotInNetwork)
		}
		return ip, nil
	}
	if ip, ok := lookupPeer(st, host); ok {
		return ip, nil
	}
	// The network may have its own DNS zones, for example for hosts behind a
	// subnet router.
	ips, err := c.srv.LookupIP(ctx, "ip", host)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("%s: %w", host, err)
	}
	for _, ip := range ips {
		if p, _ := ownerOf(st, ip.Unmap(), c.profile.AcceptRoutes); p != nil {
			return ip.Unmap(), nil
		}
	}
	return netip.Addr{}, fmt.Errorf("%s: %w", host, ErrNotInNetwork)
}

// dial connects to host only if it belongs to this network.
func (c *conn) dial(ctx context.Context, network, host string, port uint16) (net.Conn, error) {
	ip, err := c.resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	return c.srv.Dial(ctx, network, netip.AddrPortFrom(ip, port).String())
}

// dialSite is dial for a site that the user has assigned to this network. A
// site outside the network goes through the exit node, if there is one.
func (c *conn) dialSite(ctx context.Context, network, host string, port uint16) (net.Conn, error) {
	conn, err := c.dial(ctx, network, host, port)
	if err == nil || errors.Is(err, ErrOffline) {
		return conn, err
	}
	var dns *net.DNSError
	if !errors.Is(err, ErrNotInNetwork) && !errors.As(err, &dns) {
		return nil, err
	}
	st, ok := c.running()
	if !ok {
		return nil, ErrOffline
	}
	if _, want := c.wantPrefs(); want == "" {
		return nil, err
	}
	// Without a usable exit node the traffic would leave directly.
	usable := false
	for _, p := range st.Peer {
		usable = usable || p.ExitNode && p.Online
	}
	if !usable {
		return nil, ErrNoExitNode
	}
	ips, err := c.outsideIPs(ctx, host)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if conn, err = c.srv.Dial(ctx, network, netip.AddrPortFrom(ip, port).String()); err == nil {
			return conn, nil
		}
	}
	return nil, err
}

// outsideIPs returns the public addresses of host, IPv4 first.
func (c *conn) outsideIPs(ctx context.Context, host string) ([]netip.Addr, error) {
	ips := []netip.Addr{}
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = append(ips, ip)
	} else if ips, err = c.srv.LookupIP(ctx, "ip", host); err != nil || len(ips) == 0 {
		if ips, err = publicIPs(ctx, host); err != nil {
			return nil, err
		}
	}
	for i := range ips {
		ips[i] = ips[i].Unmap()
	}
	ips = slices.DeleteFunc(ips, func(ip netip.Addr) bool { return !ip.IsGlobalUnicast() || ip.IsPrivate() || tsaddr.IsTailscaleIP(ip) })
	if len(ips) == 0 {
		return nil, fmt.Errorf("%s: %w", host, ErrNotInNetwork)
	}
	slices.SortStableFunc(ips, func(a, b netip.Addr) int { return a.BitLen() - b.BitLen() })
	return ips, nil
}

func (c *conn) ping(ctx context.Context, ip netip.Addr) (*ipnstate.PingResult, error) {
	lc, err := c.srv.LocalClient()
	if err != nil {
		return nil, err
	}
	return lc.Ping(ctx, ip, tailcfg.PingDisco)
}

// pingWith returns nil if ip answers.
func (c *conn) pingWith(ctx context.Context, ip netip.Addr, kind tailcfg.PingType) error {
	lc, err := c.srv.LocalClient()
	if err != nil {
		return err
	}
	res, err := lc.Ping(ctx, ip, kind)
	if err == nil && res.Err != "" {
		err = errors.New(res.Err)
	}
	return err
}
