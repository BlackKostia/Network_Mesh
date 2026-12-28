package engine

import (
	"cmp"
	"context"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"network-mesh/internal/config"
)

// Why is the answer to "why does this address not open?".
type Why struct {
	Host string `json:"host"`
	Port uint16 `json:"port"`
	URL  string `json:"url,omitempty"` // of a web page
	// Net is the network that the address was looked for in, empty for the
	// internet. Nets are all that have it.
	Net   string   `json:"net"`
	Nets  []string `json:"nets"`
	Steps []Step   `json:"steps"`
	// Open are common ports of the device that answer. They are only looked
	// for if the wanted one does not, or if there is none.
	Open []uint16 `json:"open"`
	// Conflict is the ID of the one that takes the address away.
	Conflict string `json:"conflict,omitempty"`
}

// commonPorts are what a person may have meant.
var commonPorts = []uint16{22, 80, 443, 445, 554, 631, 3000, 3389, 5000, 5900, 8000, 8080, 8123, 8443, 9000, 32400}

// parseWanted understands an address of a site, "nas:5000", "nas" and
// "nas/photo".
func parseWanted(text string) (w Why, ok bool) {
	text = strings.TrimSpace(text)
	if scheme, _, found := strings.Cut(text, "://"); found {
		u, err := url.Parse(text)
		if err != nil || u.Hostname() == "" {
			return w, false
		}
		w.Host = u.Hostname()
		if scheme = strings.ToLower(scheme); scheme == "http" || scheme == "https" {
			u.User, u.Fragment = nil, ""
			w.URL = u.String()
		}
		if port, err := net.LookupPort("tcp", cmp.Or(u.Port(), scheme)); err == nil {
			w.Port = uint16(port)
		} else if u.Port() != "" {
			return w, false
		}
	} else {
		text, _, _ = strings.Cut(text, "/")
		w.Host = text
		if host, port, err := net.SplitHostPort(text); err == nil {
			n, err := strconv.ParseUint(port, 10, 16)
			if err != nil || n == 0 {
				return w, false
			}
			w.Host, w.Port = host, uint16(n)
		}
	}
	w.Host = normalizeHost(w.Host)
	if ip, err := netip.ParseAddr(w.Host); err == nil {
		w.Host = ip.Unmap().String()
		return w, true
	}
	return w, w.Host != "" && len(w.Host) <= 253 && !strings.ContainsAny(w.Host, " \t:@?#\\\"'<>%")
}

// Why looks for what keeps an address from opening. The network is found by
// the address unless the user names one.
func (m *Manager) Why(ctx context.Context, address, network string) (Why, error) {
	w, ok := parseWanted(address)
	if !ok {
		return w, &config.Error{Code: "bad_why", Detail: strings.TrimSpace(address)}
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	typed := w.Host
	places := m.whereIs(ctx, w.Host)
	w.Nets, w.Open = []string{}, []uint16{}
	for _, p := range places {
		w.Nets = append(w.Nets, p.net)
	}
	at := spot{net: network, host: w.Host}
	if i := slices.IndexFunc(places, func(p spot) bool { return network == "" || p.net == network }); i >= 0 {
		at = places[i]
	}
	w.Net, w.Host = at.net, at.host
	d := &diagnosis{}

	var dial siteDialer
	if w.Net == "" {
		dial = direct{}
		if !d.internet(ctx, w.Host, w.Port) {
			w.Steps = d.steps
			return w, nil
		}
	} else if _, sys := config.SystemInterface(w.Net); sys {
		t := through{m, w.Net}
		dial = t
		good := d.through(ctx, m, w.Net, w.Host, w.Port, "tcp")
		if !good && d.failed("path") && w.Port == 0 {
			// Many devices do not answer a ping and work all the same.
			w.Open = openPorts(ctx, t.dial, w.Host)
			good = len(w.Open) > 0
		}
		d.access(ctx, m, &w, typed)
		if !good {
			return m.unopened(ctx, d, w, t.dial), nil
		}
	} else {
		c := d.network(m, w.Net)
		if c == nil {
			// The way to the server needs the internet.
			if last := d.steps[len(d.steps)-1]; last.Code == "starting" && !hasInternet(ctx) {
				d.steps = slices.Insert(d.steps, 0, Step{"internet", "fail", "none", ""})
			}
			w.Steps = d.steps
			return w, nil
		}
		if c.offline() {
			if !hasInternet(ctx) {
				d.add("internet", "warn", "none", "")
			} else {
				d.add("net", "warn", "offline", c.profile.Name)
			}
		}
		dial = c
		good := d.target(ctx, c, w.Host, w.Port, "tcp", m.assigned(typed, w.Net))
		d.access(ctx, m, &w, typed)
		if !good {
			return m.unopened(ctx, d, w, c.dial), nil
		}
	}
	if w.Port == 0 && len(w.Open) == 0 && w.Net != "" {
		w.Open = openPorts(ctx, dial.dialSite, w.Host)
	}
	if w.URL != "" {
		if u, err := url.Parse(w.URL); err == nil {
			d.web(ctx, dial, u)
		}
	}
	w.Steps = d.steps
	return w, nil
}

// unopened finishes the answer for a device that does not let us in.
func (m *Manager) unopened(ctx context.Context, d *diagnosis, w Why, dial dialPort) Why {
	if d.failed("port") {
		w.Open = openPorts(ctx, dial, w.Host)
	}
	w.Steps = d.steps
	return w
}

func (d *diagnosis) failed(key string) bool {
	return slices.ContainsFunc(d.steps, func(s Step) bool { return s.Key == key && s.State != "ok" })
}

// assigned reports whether the user opens the site host through the network.
func (m *Manager) assigned(host, network string) bool {
	return slices.ContainsFunc(m.Config().Sites, func(s config.Site) bool { return s.Enabled && s.Host == host && s.Profile == network })
}

// spot is a network that has the address, and its name there.
type spot struct{ net, host string }

// whereIs lists the networks that have a device or a site, the likeliest first.
func (m *Manager) whereIs(ctx context.Context, host string) (out []spot) {
	cfg, st := m.Config(), m.State()
	add := func(network, name string) {
		if network != "" && network != config.SystemAny && !slices.ContainsFunc(out, func(p spot) bool { return p.net == network }) {
			out = append(out, spot{network, name})
		}
	}
	for _, s := range cfg.Sites {
		if s.Enabled && s.Host == host {
			add(s.Profile, host)
		}
	}
	if r, i, ok := reserveNamed(&cfg, host); ok && len(r.Ways) > 0 {
		for _, w := range append([]config.Way{r.Ways[i]}, r.Ways...) {
			add(w.Net, w.Host)
		}
	}
	// "nas.work.tsm" says which network, "nas.tsm" does not.
	short, inZone := strings.CutSuffix(host, "."+AliasZone)
	if inZone {
		if name, alias, ok := cutLast(short); ok {
			for _, p := range cfg.Profiles {
				if p.Alias == alias {
					add(p.ID, name)
				}
			}
			return out
		}
		host = short
	}
	ip, err := netip.ParseAddr(host)
	if err == nil {
		if out = append(out, m.placesOf(st, ip)...); len(out) > 0 {
			return out
		}
	}
	for _, d := range cfg.Devices {
		if strings.EqualFold(d.Name, host) || strings.EqualFold(d.Host, host) {
			add(d.Net, d.Host)
		}
	}
	if err == nil {
		return out
	}
	running := map[string]*conn{}
	for _, p := range cfg.Profiles {
		c := m.conn(p.ID)
		if c == nil {
			continue
		}
		if s, ok := c.running(); ok {
			running[p.ID] = c
			if _, ok := lookupPeer(s, host); ok {
				add(p.ID, host)
			}
		}
	}
	for _, n := range st.System {
		if n.Official == nil {
			continue
		}
		for _, p := range n.Official.Peers {
			if len(p.IPs) > 0 && (strings.EqualFold(p.Name, host) || strings.EqualFold(p.DNS, host)) {
				add(n.ID, p.IPs[0])
			}
		}
	}
	for _, d := range st.Nearby {
		if d.Name != "" && strings.EqualFold(d.Name, host) {
			add(d.Net, d.IP)
		}
	}
	if len(out) > 0 || !strings.Contains(host, ".") {
		return out
	}
	// The network that the name belongs to may be off.
	for _, p := range cfg.Profiles {
		if within(host, p.LastSuffix) {
			add(p.ID, host)
		}
	}
	if len(out) > 0 {
		return out
	}
	// Networks may have name servers of their own.
	lctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	found := make([]bool, len(cfg.Profiles)+len(st.System))
	var wg sync.WaitGroup
	for i, p := range cfg.Profiles {
		if c := running[p.ID]; c != nil {
			wg.Go(func() { _, err := c.resolve(lctx, host); found[i] = err == nil })
		}
	}
	for i, n := range st.System {
		if vpnName.MatchString(n.Name) || tunnel(n.Name) {
			wg.Go(func() {
				// A VPN's name server also knows the internet.
				ip, err := m.lookupThrough(lctx, n.Name, host)
				found[len(cfg.Profiles)+i] = err == nil && ip.IsPrivate()
			})
		}
	}
	var usual []netip.Addr
	wg.Go(func() { usual, _ = net.DefaultResolver.LookupNetIP(lctx, "ip", host) })
	wg.Wait()
	for i, p := range cfg.Profiles {
		if found[i] {
			add(p.ID, host)
		}
	}
	for i, n := range st.System {
		if found[len(cfg.Profiles)+i] {
			add(n.ID, host)
		}
	}
	for _, ip := range usual {
		if ip = ip.Unmap(); ip.IsPrivate() || ownsIP(ip) {
			for _, p := range m.placesOf(st, ip) {
				add(p.net, host)
			}
		}
	}
	return out
}

func cutLast(s string) (before, after string, ok bool) {
	i := strings.LastIndexByte(s, '.')
	if i <= 0 {
		return s, "", false
	}
	return s[:i], s[i+1:], true
}

// placesOf lists the networks that lead to ip, the narrowest way first.
func (m *Manager) placesOf(st State, ip netip.Addr) []spot {
	m.mu.Lock()
	b := m.book
	m.mu.Unlock()
	if b != nil {
		if t, ok := b.lookup(ip); ok { // an address that the app gave out
			if t.Reserve != "" {
				if r, i, ok := m.reserveOf(t); ok {
					return []spot{{r.Ways[i].Net, r.Ways[i].Host}}
				}
			}
			if s, ok := m.site(t.Host); t.Net == "" && ok {
				return []spot{{s.Profile, s.Host}}
			}
			if t.Net != "" {
				return []spot{{t.Net, cmp.Or(m.nameOf(ip), t.Host)}}
			}
		}
	}
	type way struct {
		spot
		bits int
	}
	var ways []way
	add := func(network string, bits int) {
		if i := slices.IndexFunc(ways, func(w way) bool { return w.net == network }); i >= 0 {
			ways[i].bits = max(ways[i].bits, bits)
		} else {
			ways = append(ways, way{spot{network, ip.String()}, bits})
		}
	}
	for _, p := range st.Profiles {
		if c := m.conn(p.ID); c != nil {
			if s, ok := c.running(); ok {
				if peer, bits := ownerOf(s, ip, p.AcceptRoutes); peer != nil && bits > 0 {
					add(p.ID, bits)
				}
			}
		}
	}
	for _, r := range sysRoutes() {
		if r.Dst.Bits() > 1 && r.Dst.Contains(ip) { // 0 and 1 are the internet
			add(config.SystemPrefix+r.Iface, r.Dst.Bits())
		}
	}
	slices.SortStableFunc(ways, func(a, b way) int { return cmp.Compare(b.bits, a.bits) })
	var out []spot
	for _, w := range ways {
		out = append(out, w.spot)
	}
	return out
}

// access tells whether the other programs of this computer get there as well.
func (d *diagnosis) access(ctx context.Context, m *Manager, w *Why, typed string) {
	st := m.State()
	name, sys := config.SystemInterface(w.Net)
	if !sys {
		switch a := st.AllApps; {
		case a.State != "on":
			d.add("access", "warn", "off", "")
		case a.Names == "blocked":
			d.add("access", "fail", "names", "")
		case a.NoShort && !strings.Contains(typed, "."):
			d.add("access", "warn", "short", typed+"."+AliasZone)
		default:
			d.add("access", "ok", "apps", "")
		}
		return
	}
	if name == "" || !(system{iface: name}).ready() {
		return
	}
	ip, err := netip.ParseAddr(w.Host)
	if err != nil {
		lctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		ips, err := net.DefaultResolver.LookupNetIP(lctx, "ip", w.Host)
		cancel()
		if err != nil || len(ips) == 0 {
			d.add("access", "warn", "dns", w.Host)
			return
		}
		ip = ips[0].Unmap()
	}
	if (system{iface: name}).reaches(ip) {
		d.add("access", "ok", "apps", "")
		return
	}
	for _, c := range st.Conflicts {
		if p, err := netip.ParsePrefix(c.Net); err == nil && p.Contains(ip) && (c.A.Side == "if:"+name || c.B.Side == "if:"+name) {
			w.Conflict = c.ID
		}
	}
	d.add("access", "fail", "taken", ip.String())
}

// internet checks an address that is in none of the networks.
func (d *diagnosis) internet(ctx context.Context, host string, port uint16) bool {
	lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	ips, err := net.DefaultResolver.LookupNetIP(lctx, "ip", host)
	cancel()
	if err != nil || len(ips) == 0 {
		if strings.Contains(host, ".") && !hasInternet(ctx) {
			return d.add("internet", "fail", "none", "")
		}
		return d.add("find", "fail", "nowhere", host)
	}
	if ip := ips[0].Unmap(); ip.IsPrivate() || ownsIP(ip) {
		return d.add("find", "fail", "noway", ip.String())
	}
	d.add("find", "ok", "internet", ips[0].Unmap().String())
	if port == 0 {
		return true
	}
	if d.port(ctx, direct{}.dial, host, port, "tcp") {
		return true
	}
	if !hasInternet(ctx) {
		d.steps = slices.Insert(d.steps, 0, Step{"internet", "fail", "none", ""})
	}
	return false
}

// direct opens addresses the way every program of the computer does.
type direct struct{}

func (direct) dial(ctx context.Context, network, host string, port uint16) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, network, net.JoinHostPort(host, strconv.Itoa(int(port))))
}

func (t direct) dialSite(ctx context.Context, network, host string, port uint16) (net.Conn, error) {
	return t.dial(ctx, network, host, port)
}

type dialPort = func(context.Context, string, string, uint16) (net.Conn, error)

// openPorts tries what devices usually offer.
func openPorts(ctx context.Context, dial dialPort, host string) []uint16 {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	open := make([]bool, len(commonPorts))
	var wg sync.WaitGroup
	for i, p := range commonPorts {
		wg.Go(func() {
			if c, err := dial(ctx, "tcp", host, p); err == nil {
				c.Close()
				open[i] = true
			}
		})
	}
	wg.Wait()
	out := []uint16{}
	for i, p := range commonPorts {
		if open[i] {
			out = append(out, p)
		}
	}
	return out
}

// hasInternet asks well-known name servers for a connection. Tests replace it.
var hasInternet = func(ctx context.Context) bool {
	return internetBy(ctx, func(ctx context.Context, s string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", s)
	})
}

func internetBy(ctx context.Context, dial func(context.Context, string) (net.Conn, error)) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	servers := []string{"1.1.1.1:443", "8.8.8.8:443", "9.9.9.9:443"}
	yes := make(chan bool, len(servers))
	for _, s := range servers {
		go func() {
			c, err := dial(ctx, s)
			if err == nil {
				c.Close()
			}
			yes <- err == nil
		}()
	}
	for range servers {
		if <-yes {
			return true
		}
	}
	return false
}
