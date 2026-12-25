package engine

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"network-mesh/internal/config"
)

// Step is one check on the way to a device, a port or a site. The UI turns Key
// and Code into words.
type Step struct {
	Key    string `json:"key"`   // net, find, device, path, port, web, permit, route, listen, adapter or names
	State  string `json:"state"` // ok, warn or fail
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

// Report is the result of checking one thing.
type Report struct {
	Kind  string `json:"kind"` // profile, bridge, forward, site or apps
	ID    string `json:"id"`
	Steps []Step `json:"steps"`
}

type diagnosis struct{ steps []Step }

func (d *diagnosis) add(key, state, code, detail string) bool {
	d.steps = append(d.steps, Step{key, state, code, detail})
	return state != "fail"
}

// network checks that a network is connected.
func (d *diagnosis) network(m *Manager, id string) *conn {
	m.mu.Lock()
	p := m.cfg.Profile(id)
	if p == nil {
		m.mu.Unlock()
		d.add("net", "fail", "off", "")
		return nil
	}
	s := m.profileStateLocked(*p)
	c := m.conns[id]
	m.mu.Unlock()
	if s.State != "on" {
		d.add("net", "fail", s.State, cmp.Or(s.Error, s.Name))
		return nil
	}
	if s.KeyEnds != nil && time.Until(*s.KeyEnds) < 7*24*time.Hour {
		d.add("net", "warn", "key", s.Name)
	} else {
		d.add("net", "ok", "on", s.Name)
	}
	return c
}

// target checks the way to a port of a device in network c.
func (d *diagnosis) target(ctx context.Context, c *conn, host string, port uint16, proto string, site bool) bool {
	st, ok := c.running()
	if !ok {
		return d.add("net", "fail", "starting", c.profile.Name)
	}
	ip, err := c.resolve(ctx, host)
	dial := c.dial
	if err != nil {
		var dns *net.DNSError
		outside := errors.Is(err, ErrNotInNetwork) || errors.As(err, &dns)
		_, exit := c.wantPrefs()
		switch {
		case !outside:
			return d.add("find", "fail", "error", err.Error())
		case !site || exit == "":
			return d.add("find", "fail", "missing", host)
		}
		dial = c.dialSite
		d.add("find", "ok", "exit", c.profile.Name)
	} else {
		peer, bits := ownerOf(st, ip, c.profile.AcceptRoutes)
		if peer == nil {
			return d.add("find", "fail", "missing", host)
		}
		name, _, _ := strings.Cut(normalizeHost(peer.DNSName), ".")
		if bits < 128 {
			d.add("find", "ok", "router", ip.String()+" · "+name)
		} else {
			d.add("find", "ok", "found", name+" · "+ip.String())
		}
		if !peer.Online {
			seen := ""
			if !peer.LastSeen.IsZero() {
				seen = peer.LastSeen.Format(time.RFC3339)
			}
			return d.add("device", "fail", "offline", seen)
		}
		pctx, cancel := context.WithTimeout(ctx, 6*time.Second)
		r, err := c.ping(pctx, peer.TailscaleIPs[0])
		cancel()
		switch {
		case err != nil || r.Err != "":
			d.add("path", "warn", "silent", "")
		case r.Endpoint != "":
			d.add("path", "ok", "direct", fmt.Sprintf("%.1f", r.LatencySeconds*1000))
		default:
			d.add("path", "ok", "relay", fmt.Sprintf("%.1f", r.LatencySeconds*1000))
		}
	}
	if port == 0 {
		return true
	}
	return d.port(ctx, dial, host, port, proto)
}

func (d *diagnosis) port(ctx context.Context, dial func(context.Context, string, string, uint16) (net.Conn, error), host string, port uint16, proto string) bool {
	num := fmt.Sprint(port)
	if proto == "udp" {
		return d.add("port", "warn", "udp", num) // UDP does not say whether anybody listens
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	c, err := dial(ctx, "tcp", host, port)
	switch {
	case err == nil:
		c.Close()
		return d.add("port", "ok", "open", num)
	case errors.Is(err, ErrNoExitNode):
		return d.add("port", "fail", "exit", num)
	case errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(err.Error(), "refused"):
		return d.add("port", "fail", "closed", num)
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "timed out"):
		return d.add("port", "fail", "timeout", num)
	}
	return d.add("port", "fail", "error", num+": "+err.Error())
}

// web asks a site for its first page.
func (d *diagnosis) web(ctx context.Context, c siteDialer, u *url.URL) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tr := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, p, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			port, err := net.LookupPort("tcp", p)
			if err != nil {
				return nil, err
			}
			return c.dialSite(ctx, "tcp", normalizeHost(host), uint16(port))
		},
	}
	client := http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		d.add("web", "fail", "error", err.Error())
		return
	}
	r, err := client.Do(req)
	if err != nil {
		var cert *tls.CertificateVerificationError
		var host x509.HostnameError
		switch {
		case errors.As(err, &host):
			d.add("web", "fail", "certname", "")
		case errors.As(err, &cert):
			d.add("web", "fail", "cert", cert.Err.Error())
		case strings.Contains(err.Error(), "server gave HTTP response to HTTPS client"):
			d.add("web", "fail", "nohttps", "")
		default:
			var ue *url.Error
			if errors.As(err, &ue) {
				err = ue.Err
			}
			d.add("web", "fail", "error", err.Error())
		}
		return
	}
	io.CopyN(io.Discard, r.Body, 1024)
	r.Body.Close()
	if r.StatusCode >= 500 {
		d.add("web", "warn", "status", r.Status)
	} else {
		d.add("web", "ok", "answers", r.Status)
	}
}

// CheckDevice checks the way to a device of a network, and to one of its ports
// unless port is 0.
func (m *Manager) CheckDevice(ctx context.Context, profile, host string, port uint16) Report {
	d := &diagnosis{}
	if _, sys := config.SystemInterface(profile); sys {
		if d.through(ctx, m, profile, host, port, "tcp") && host == "" {
			d.answers(m, profile)
		}
	} else if c := d.network(m, profile); c != nil && host != "" {
		d.target(ctx, c, host, port, "tcp", false)
	}
	return Report{"profile", profile, d.steps}
}

// Check examines one bridge, local port or site.
func (m *Manager) Check(ctx context.Context, kind, id string) (Report, error) {
	d := &diagnosis{}
	cfg, state := m.Config(), m.State()
	switch kind {
	case "profile":
		if _, sys := config.SystemInterface(id); !sys && cfg.Profile(id) == nil {
			return Report{}, &config.Error{Code: "not_found"}
		}
		return m.CheckDevice(ctx, id, "", 0), nil
	case "site":
		i := slices.IndexFunc(cfg.Sites, func(s config.Site) bool { return s.ID == id })
		if i < 0 {
			return Report{}, &config.Error{Code: "not_found"}
		}
		s := cfg.Sites[i]
		u, err := url.Parse(s.URL)
		if err != nil {
			return Report{}, err
		}
		port, err := net.LookupPort("tcp", cmp.Or(u.Port(), u.Scheme))
		if err != nil {
			return Report{}, err
		}
		if _, sys := config.SystemInterface(s.Profile); sys {
			if d.through(ctx, m, s.Profile, s.Host, uint16(port), "tcp") {
				d.web(ctx, through{m, s.Profile}, u)
			}
		} else if c := d.network(m, s.Profile); c != nil && d.target(ctx, c, s.Host, uint16(port), "tcp", true) {
			d.web(ctx, c, u)
		}
	case "forward":
		i := slices.IndexFunc(state.Forwards, func(f ForwardState) bool { return f.ID == id })
		if i < 0 {
			return Report{}, &config.Error{Code: "not_found"}
		}
		f := state.Forwards[i]
		if f.State == "error" {
			d.add("listen", "fail", "error", f.Error)
		}
		if _, sys := config.SystemInterface(f.Profile); sys {
			d.through(ctx, m, f.Profile, f.TargetHost, f.TargetPort, f.Proto)
		} else if c := d.network(m, f.Profile); c != nil {
			d.target(ctx, c, f.TargetHost, f.TargetPort, f.Proto, false)
		}
	case "apps":
		d.allApps(m, state)
	case "bridge":
		i := slices.IndexFunc(state.Bridges, func(b BridgeState) bool { return b.ID == id })
		if i < 0 {
			return Report{}, &config.Error{Code: "not_found"}
		}
		d.bridge(ctx, m, state.Bridges[i])
	default:
		return Report{}, &config.Error{Code: "not_found"}
	}
	return Report{kind, id, d.steps}, nil
}

func (d *diagnosis) bridge(ctx context.Context, m *Manager, b BridgeState) {
	if sys, ok := systemSide(b.From, 0); !ok {
		if d.network(m, b.From) == nil {
			return
		}
	} else if !d.system(sys) {
		return
	}
	switch b.State {
	case "permit":
		d.add("permit", "fail", "needed", "")
	case "approval":
		d.add("route", "fail", "approval", strings.Join(b.Subnets, ", "))
	case "error":
		d.add("listen", "fail", "error", cmp.Or(b.Error, b.ErrCode))
	case "on", "noroute":
		d.add("listen", "ok", "on", "")
	}
	host := b.TargetHost
	if b.Kind == config.BridgeSubnet && len(b.Subnets) > 0 {
		p, err := netip.ParsePrefix(b.Subnets[0])
		if err != nil {
			return
		}
		host = p.Addr().Next().String()
	}
	if sys, ok := systemSide(b.To, m.Config().Settings.ProxyPort); ok {
		if !d.system(sys) || b.Kind == config.BridgeSubnet && !d.sysRoute(sys, host) {
			return
		}
		if b.TargetPort != 0 {
			d.port(ctx, sys.dial, host, b.TargetPort, b.Proto)
		}
		return
	}
	if c := d.network(m, b.To); c != nil {
		d.target(ctx, c, host, b.TargetPort, b.Proto, false)
	}
}

func (d *diagnosis) system(s system) bool {
	if !s.ready() {
		return d.add("net", "fail", "down", s.iface)
	}
	return d.add("net", "ok", "on", s.iface)
}

func (d *diagnosis) sysRoute(s system, host string) bool {
	ip, err := netip.ParseAddr(host)
	if err != nil || !s.reaches(ip) {
		return d.add("route", "fail", "none", s.iface)
	}
	return d.add("route", "ok", "found", s.iface)
}

// allApps checks what every program needs to reach the devices.
func (d *diagnosis) allApps(m *Manager, state State) {
	s := state.AllApps
	switch s.State {
	case "permit":
		d.add("adapter", "fail", "permit", "")
		return
	case "error":
		d.add("adapter", "fail", "error", s.Error)
		return
	case "on":
		d.add("adapter", "ok", "on", state.Settings.PoolNet)
	default:
		d.add("adapter", "warn", "starting", "")
		return
	}
	if p, err := netip.ParsePrefix(state.Settings.PoolNet); err == nil && taken(p) >= broad {
		d.add("adapter", "warn", "taken", state.Settings.PoolNet)
	}
	switch s.Names {
	case "ok":
		if s.NoShort {
			d.add("names", "warn", "short", "")
		} else {
			d.add("names", "ok", "ok", "")
		}
	case "blocked":
		d.add("names", "fail", "blocked", "")
	default:
		d.add("names", "warn", "wait", "")
	}
	for _, id := range s.Other {
		for _, p := range state.Profiles {
			if p.ID == id {
				d.add("names", "warn", "other", p.Name)
			}
		}
	}
}

// CheckAll examines everything that is turned on.
func (m *Manager) CheckAll(ctx context.Context) []Report {
	cfg := m.Config()
	type item struct{ kind, id string }
	var items []item
	if cfg.Settings.AllApps {
		items = append(items, item{"apps", ""})
	}
	for _, p := range cfg.Profiles {
		if p.Enabled {
			items = append(items, item{"profile", p.ID})
		}
	}
	for _, b := range cfg.Bridges {
		if b.Enabled {
			items = append(items, item{"bridge", b.ID})
		}
	}
	for _, n := range systemNets() {
		if vpnName.MatchString(n.Name) || tunnel(n.Name) {
			items = append(items, item{"profile", n.ID})
		}
	}
	for _, s := range cfg.Sites {
		if s.Enabled {
			items = append(items, item{"site", s.ID})
		}
	}
	for _, f := range cfg.Forwards {
		if f.Enabled {
			items = append(items, item{"forward", f.ID})
		}
	}
	out := make([]Report, len(items))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i, it := range items {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			r, err := m.Check(ctx, it.kind, it.id)
			if err != nil {
				r = Report{it.kind, it.id, []Step{{"net", "fail", "error", err.Error()}}}
			}
			out[i] = r
		})
	}
	wg.Wait()
	return out
}
