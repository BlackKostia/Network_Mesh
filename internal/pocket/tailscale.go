package pocket

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/publicsuffix"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/net/tsaddr"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"

	"network-mesh/internal/tsclose"
	"network-mesh/internal/vault"
	"network-mesh/internal/vault/tsstate"
)

func init() {
	// tsnet falls back to these variables, which would silently give every
	// network the same key or server.
	for _, v := range []string{"TS_AUTHKEY", "TS_AUTH_KEY", "TS_CONTROL_URL", "TS_CLIENT_SECRET", "TS_CLIENT_ID", "TS_ID_TOKEN", "TS_AUDIENCE"} {
		os.Unsetenv(v)
	}
}

const (
	loginGrace = 10 * time.Second // for the login that a start begins itself
	loginRetry = 30 * time.Second
)

// tsNet is a running Tailscale or Headscale network: one node of its own.
type tsNet struct {
	journal
	srv     *tsnet.Server
	store   *tsstate.Store
	subnets bool
	changed func()
	cancel  context.CancelFunc
	done    chan struct{}
	poke    chan struct{}
	started atomic.Bool

	mu   sync.Mutex
	st   *ipnstate.Status
	err  error
	want string // the exit node
}

func netDir(dir, id string) string { return filepath.Join(dir, "networks", id) }

func startTailscale(v *vault.Vault, dir string, n Net, authKey, hostname string, changed func()) (*tsNet, error) {
	path := netDir(dir, n.ID)
	store, err := tsstate.Open(v, path, n.ID)
	if err != nil {
		return nil, secretError(err)
	}
	if n.Hostname != "" {
		hostname = n.Hostname
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &tsNet{store: store, subnets: n.Subnets, want: n.Exit, changed: changed, cancel: cancel, done: make(chan struct{}), poke: make(chan struct{}, 1)}
	t.srv = &tsnet.Server{Dir: path, Store: store, Hostname: hostname, ControlURL: n.Server, AuthKey: authKey, UserLogf: t.logf}
	go t.run(ctx)
	return t, nil
}

func (t *tsNet) run(ctx context.Context) {
	defer close(t.done)
	// Close must not run at the same time as Start, so one goroutine does both.
	defer tsclose.Close(t.srv)
	fail := func(err error) {
		t.logf("start failed: %v", err)
		t.mu.Lock()
		t.err = err
		t.mu.Unlock()
		t.changed()
	}
	if err := t.srv.Start(); err != nil {
		fail(err)
		return
	}
	t.started.Store(true)
	t.moved() // the connection may have changed while it started
	// A phone in a network is no way in: whoever connects to it gets refused.
	defer t.srv.RegisterFallbackTCPHandler(func(_, _ netip.AddrPort) (func(net.Conn), bool) { return nil, true })()
	lc, err := t.srv.LocalClient()
	if err != nil {
		fail(err)
		return
	}
	applied, havePrefs, lastKey := "", false, ""
	// Start has just begun a login of its own when one is needed. A second one
	// next to it would register the phone twice.
	lastLogin := time.Now().Add(loginGrace - loginRetry)
	pause := time.Second
	stuck := time.Now()
	for {
		t.mu.Lock()
		want := t.want
		t.mu.Unlock()
		if !havePrefs || want != applied {
			_, err := lc.EditPrefs(ctx, &ipn.MaskedPrefs{
				Prefs:         ipn.Prefs{RouteAll: t.subnets, ExitNodeID: tailcfg.StableNodeID(want)},
				ExitNodeIDSet: true, ExitNodeIPSet: true, RouteAllSet: true,
			})
			if err == nil {
				applied, havePrefs = want, true
			} else if ctx.Err() == nil {
				t.logf("setting preferences: %v", err)
			}
		}
		st, err := lc.Status(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			t.mu.Lock()
			t.st = st
			t.mu.Unlock()
			// The server ends an unfinished login after a while, and an expired
			// key needs a new one. Either way ask for a fresh login page.
			if st.BackendState == ipn.NeedsLogin.String() && st.AuthURL == "" && time.Since(lastLogin) > loginRetry {
				lastLogin = time.Now()
				if err := lc.StartLoginInteractive(ctx); err != nil && ctx.Err() == nil {
					t.logf("login: %v", err)
				}
			}
			key := fmt.Sprint(st.BackendState, st.AuthURL, st.TailscaleIPs, suffixOf(st), t.routes(), t.exit())
			if key != lastKey {
				lastKey = key
				t.logf("state: %s", st.BackendState)
				t.changed()
			}
			// A connected network changes rarely, and each look costs battery.
			pause = time.Second
			if st.BackendState != ipn.Starting.String() && st.BackendState != ipn.NoState.String() {
				stuck = time.Now()
			} else if time.Since(stuck) > 15*time.Second && awake() {
				// Between two tries of its own can be minutes.
				t.logf("still starting, tries again")
				t.moved()
				stuck = time.Now()
			}
			if st.BackendState == ipn.Running.String() {
				pause = 5 * time.Second
				if !awake() {
					pause = time.Minute
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.poke:
		case <-time.After(pause):
		}
	}
}

func (t *tsNet) nudge() {
	select {
	case t.poke <- struct{}{}:
	default:
	}
}

func (t *tsNet) setExit(id string) {
	t.mu.Lock()
	same := t.want == id
	t.want = id
	t.mu.Unlock()
	if !same {
		t.nudge()
	}
}

func (t *tsNet) running() (*ipnstate.Status, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.st, t.st != nil && t.st.BackendState == ipn.Running.String() && len(t.st.TailscaleIPs) > 0
}

func suffixOf(st *ipnstate.Status) string {
	if st == nil || st.CurrentTailnet == nil {
		return ""
	}
	return strings.ToLower(strings.Trim(st.CurrentTailnet.MagicDNSSuffix, "."))
}

func (t *tsNet) status() Status {
	t.mu.Lock()
	st, err := t.st, t.err
	t.mu.Unlock()
	s := Status{State: stStarting, IPs: []string{}, Peers: []Peer{}}
	if err != nil {
		s.State, s.Error = stError, err.Error()
		return s
	}
	if st == nil {
		return s
	}
	for _, ip := range st.TailscaleIPs {
		s.IPs = append(s.IPs, ip.String())
	}
	switch st.BackendState {
	case ipn.Running.String():
		s.State = stOn
	case ipn.NeedsLogin.String():
		if st.AuthURL != "" {
			s.State, s.URL = stLogin, st.AuthURL
		}
	case ipn.NeedsMachineAuth.String():
		s.State, s.Code = stApproval, "ts_approve"
	}
	for _, p := range st.Peer {
		if len(p.TailscaleIPs) == 0 {
			continue
		}
		q := Peer{ID: string(p.ID), Name: normalize(p.DNSName), OS: p.OS, Online: p.Online, Exit: p.ExitNodeOption}
		if q.Name == "" {
			q.Name = p.HostName
		}
		for _, ip := range p.TailscaleIPs {
			q.IPs = append(q.IPs, ip.String())
		}
		s.Peers = append(s.Peers, q)
	}
	slices.SortFunc(s.Peers, func(a, b Peer) int { return strings.Compare(a.Name, b.Name) })
	return s
}

// routes holds the whole range of Tailscale's addresses, so that a device that
// comes later needs no new VPN on the phone.
func (t *tsNet) routes() []netip.Prefix {
	st, ok := t.running()
	if !ok {
		return nil
	}
	out := []netip.Prefix{tsaddr.CGNATRange(), tsaddr.TailscaleULARange()}
	if t.subnets {
		for _, p := range st.Peer {
			if p.PrimaryRoutes == nil {
				continue
			}
			for _, r := range p.PrimaryRoutes.All() {
				out = append(out, r)
			}
		}
	}
	out = specific(out)
	slices.SortFunc(out, func(a, b netip.Prefix) int { return strings.Compare(a.String(), b.String()) })
	return out
}

// owns is about devices and the networks behind them. The server cannot claim
// addresses for its devices that Tailscale does not give out.
func (t *tsNet) owns(ip netip.Addr) int {
	st, ok := t.running()
	if !ok {
		return -1
	}
	best := -1
	for _, p := range st.Peer {
		if tsaddr.IsTailscaleIP(ip) && slices.Contains(p.TailscaleIPs, ip) {
			return ip.BitLen()
		}
		if t.subnets && p.PrimaryRoutes != nil {
			best = max(best, longest(p.PrimaryRoutes.AsSlice(), ip))
		}
	}
	return best
}

// exit reports whether the chosen exit node works. Without it the traffic
// would leave in the open.
func (t *tsNet) exit() bool {
	st, ok := t.running()
	if !ok {
		return false
	}
	for _, p := range st.Peer {
		if p.ExitNode && p.Online {
			return true
		}
	}
	return false
}

func (t *tsNet) dial(ctx context.Context, network string, dst netip.AddrPort) (net.Conn, error) {
	if _, ok := t.running(); !ok {
		return nil, errOffline
	}
	if t.owns(dst.Addr()) < 0 && !t.exit() {
		return nil, errNotIn
	}
	return t.srv.Dial(ctx, network, dst.String())
}

func (t *tsNet) lookup(ctx context.Context, host string) (netip.Addr, error) {
	st, ok := t.running()
	if !ok {
		return netip.Addr{}, errOffline
	}
	for _, p := range st.Peer {
		full := normalize(p.DNSName)
		short, _, _ := strings.Cut(full, ".")
		if len(p.TailscaleIPs) > 0 && full != "" && (host == full || host == short && strings.HasSuffix(full, "."+suffixOf(st))) {
			return p.TailscaleIPs[0], nil
		}
	}
	ips, err := t.srv.LookupIP(ctx, "ip", host)
	if err != nil {
		return netip.Addr{}, err
	}
	for _, ip := range ips {
		if t.owns(ip.Unmap()) >= 0 {
			return ip.Unmap(), nil
		}
	}
	return netip.Addr{}, errNoName
}

func (t *tsNet) ping(ctx context.Context, ip netip.Addr) error {
	lc, err := t.srv.LocalClient()
	if err != nil {
		return err
	}
	kind := tailcfg.PingDisco
	if !tsaddr.IsTailscaleIP(ip) {
		kind = tailcfg.PingICMP
	}
	res, err := lc.Ping(ctx, ip, kind)
	if err == nil && res.Err != "" {
		err = errors.New(res.Err)
	}
	return err
}

func (t *tsNet) servers() []netip.AddrPort { return nil }

func (t *tsNet) domains() []string {
	st, _ := t.running()
	if s := suffixOf(st); s != "" {
		return []string{s}
	}
	return nil
}

func (t *tsNet) moved() {
	// Before Start is done the server has no parts yet; run looks again then.
	if t.started.Load() {
		if m, ok := t.srv.Sys().NetMon.GetOK(); ok {
			m.InjectEvent()
		}
	}
	t.nudge()
}

func (t *tsNet) close() {
	t.cancel()
	select { // it may want to upload its last log lines
	case <-t.done:
	case <-time.After(5 * time.Second):
	}
}

// logout tells the server to forget the phone, if it can be reached.
func (t *tsNet) logout() {
	if lc, err := t.srv.LocalClient(); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		lc.Logout(ctx)
	}
}

// within reports whether name is zone or a name inside it.
func within(name, zone string) bool {
	return zone != "" && (name == zone || strings.HasSuffix(name, "."+zone))
}

const officialZone = "ts.net"

// official reports whether a login server belongs to Tailscale, which alone
// gives out names in officialZone. Tests replace it.
var official = func(server string) bool {
	if server == "" {
		return true
	}
	u, err := url.Parse(server)
	return err == nil && u.Scheme == "https" && (u.Hostname() == "tailscale.com" || strings.HasSuffix(u.Hostname(), ".tailscale.com"))
}

// mayName reports whether the server of network id may answer for all names in
// zone. A server decides what its own devices are called, but it must not take
// over the names of another network or of the internet.
func (c *Config) mayName(id, zone string) bool {
	n := c.net(id)
	if n == nil || !validDomain(zone) || within(zone, Zone) || within(zone, "arpa") {
		return false
	}
	if slices.Contains(n.Domains, zone) {
		return true // the user says so
	}
	if within(zone, officialZone) {
		if n.Kind != KindTailscale || zone == officialZone || !official(n.Server) {
			return false
		}
	} else if top, icann := publicsuffix.PublicSuffix(zone); top == zone && (icann || strings.Contains(zone, ".")) {
		return false // such as "com" or "co.uk"
	}
	for _, o := range c.Nets {
		if o.ID == id {
			continue
		}
		for _, d := range append(slices.Clone(o.Domains), o.Suffix) {
			if d != "" && (within(zone, d) || within(d, zone)) && (o.Server != n.Server || o.Kind != n.Kind) {
				return false
			}
		}
	}
	return true
}
