package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/vpn"
)

// siteDialer opens sites through one network.
type siteDialer interface {
	dialSite(ctx context.Context, network, host string, port uint16) (net.Conn, error)
}

// through leads into one network of the computer, such as a WireGuard or
// OpenVPN connection. It always uses that network's own adapter, whatever the
// routes say, so nothing leaves another way.
type through struct {
	m  *Manager
	id string
}

func (t through) dialSite(ctx context.Context, network, host string, port uint16) (net.Conn, error) {
	return t.dial(ctx, network, host, port)
}

func (t through) dial(ctx context.Context, network, host string, port uint16) (net.Conn, error) {
	sys, _ := systemSide(t.id, 0)
	if sys.iface == "" || !sys.ready() {
		return nil, ErrOffline
	}
	ips, err := t.lookup(ctx, sys.iface, host)
	if err != nil {
		return nil, err
	}
	err = fmt.Errorf("%s: %w", host, ErrNotInNetwork)
	for _, ip := range ips {
		c, derr := dialThrough(ctx, sys.iface, network, netip.AddrPortFrom(ip, port))
		if derr == nil {
			return c, nil
		}
		err = derr
	}
	return nil, err
}

// lookup asks the name servers of the network first. Names of a home network,
// and those that it does not know, are for the computer's usual way.
func (t through) lookup(ctx context.Context, iface, host string) ([]netip.Addr, error) {
	host = normalizeHost(host)
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip.Unmap()}, nil
	}
	if strings.Contains(host, ".") && !strings.HasSuffix(host, ".local") {
		lctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		ip, err := t.m.lookupThrough(lctx, iface, host)
		cancel()
		if err == nil && !t.m.ours(ip) {
			return []netip.Addr{ip}, nil
		}
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, ip := range ips {
		if ip = ip.Unmap(); !t.m.ours(ip) { // else the way would lead back here
			out = append(out, ip)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: %w", host, errNoName)
	}
	return out, nil
}

// ours reports whether the app itself has given out the address.
func (m *Manager) ours(ip netip.Addr) bool {
	s := m.Config().Settings
	return slices.ContainsFunc([]string{s.PoolNet, s.VirtualNet}, func(n string) bool {
		p, err := netip.ParsePrefix(n)
		return err == nil && p.Contains(ip)
	})
}

// nameOfNet is what the user calls a network.
func (m *Manager) nameOfNet(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.cfg.Profile(id); p != nil {
		return p.Name
	}
	if n := m.vpnNames[id]; n != "" {
		return n
	}
	name, _ := config.SystemInterface(id)
	if name != "" && (m.official.get() != nil || m.netbird.get() != nil) {
		nets := systemNets()
		m.tellOfficial(nets)
		for _, n := range nets {
			if n.Name == name && n.Official != nil {
				return cmp.Or(n.Official.Tailnet, name)
			}
		}
	}
	return name
}

var errNoPing = errors.New("the program ping is not installed")

// ping asks a device for a sign of life with the system's own program, which
// needs no rights.
func (s system) ping(ctx context.Context, ip netip.Addr) (float64, error) {
	if !s.ready() {
		return 0, ErrOffline
	}
	if _, err := exec.LookPath("ping"); err != nil && runtime.GOOS == "linux" { // a small system may lack it
		return 0, errNoPing
	}
	text := pingOutput(ctx, s, ip)
	if ms, ok := parsePing(text); ok {
		return ms, nil
	}
	return 0, errors.New("no answer")
}

// PingThrough asks a device for a sign of life through an adapter.
func PingThrough(ctx context.Context, iface string, ip netip.Addr) error {
	_, err := system{iface: iface}.ping(ctx, ip)
	return err
}

var pingRE = regexp.MustCompile(`[=<]\s?(\d+(?:[.,]\d+)?)\s?\D{0,8}(?:\s*TTL=|\s*$)`)

// parsePing reads the delay from "ttl=64 time=0.045 ms" or, in any language,
// "time<1ms TTL=128".
func parsePing(text string) (float64, bool) {
	for line := range strings.Lines(text) {
		if !strings.Contains(strings.ToUpper(line), "TTL=") {
			continue
		}
		if f := pingRE.FindStringSubmatch(strings.TrimSpace(line)); f != nil {
			var ms float64
			fmt.Sscanf(strings.Replace(f[1], ",", ".", 1), "%g", &ms)
			return ms, true
		}
	}
	return 0, false
}

// through checks the way to a device in a network of the computer.
func (d *diagnosis) through(ctx context.Context, m *Manager, id, host string, port uint16, proto string) bool {
	sys, _ := systemSide(id, 0)
	name := m.nameOfNet(id)
	if !sys.ready() {
		return d.add("net", "fail", "down", name)
	}
	d.add("net", "ok", "on", name)
	if host == "" {
		return true
	}
	t := through{m, id}
	ips, err := t.lookup(ctx, sys.iface, host)
	if err != nil {
		return d.add("find", "fail", "missing", host)
	}
	d.add("find", "ok", "found", ips[0].String())
	pctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	ms, err := sys.ping(pctx, ips[0])
	cancel()
	switch {
	case err == nil:
		d.add("path", "ok", "direct", fmt.Sprintf("%.1f", ms))
	case port == 0:
		return d.add("path", "warn", map[bool]string{false: "silent", true: "noping"}[errors.Is(err, errNoPing)], "")
	}
	if port == 0 {
		return true
	}
	return d.port(ctx, t.dial, host, port, proto)
}

// answers tells whether anything comes back through a VPN. WireGuard counts as
// on even if its server is gone.
func (d *diagnosis) answers(m *Manager, id string) {
	iface, _ := config.SystemInterface(id)
	if !vpnName.MatchString(iface) && !tunnel(iface) {
		return
	}
	for _, c := range netsetup.Counters([]string{iface}) {
		if c.Name == iface && c.Out > 0 {
			if c.In == 0 {
				d.add("server", "fail", "silent", "")
			} else {
				d.add("server", "ok", "answers", "")
			}
		}
	}
}

var vpnName = regexp.MustCompile(`(?i)^(zt|zerotier|wg|wireguard|tun|tap|tailscale|openvpn|wt\d)`)

// findVPNs is replaced by tests.
var findVPNs = func() []vpn.VPN { return vpn.Find(nil).VPNs }

// usesVPNs reports whether the settings name a VPN of another program.
func usesVPNs(c config.Config) bool {
	var ids []string
	for _, b := range c.Bridges {
		ids = append(ids, b.To)
	}
	for _, f := range c.Forwards {
		ids = append(ids, f.Profile)
	}
	for _, s := range c.Sites {
		ids = append(ids, s.Profile, s.Backup)
	}
	for _, r := range c.Reserves {
		for _, w := range r.Ways {
			ids = append(ids, w.Net)
		}
	}
	for _, p := range c.Programs {
		ids = append(ids, p.Net)
	}
	for _, d := range c.Devices {
		ids = append(ids, d.Net)
	}
	for _, w := range c.Watches {
		ids = append(ids, w.Net)
	}
	for _, v := range c.Invites {
		ids = append(ids, v.Net, v.Via)
	}
	for _, v := range c.Modes {
		ids = append(ids, v.VPNs...)
	}
	return slices.ContainsFunc(ids, config.IsVPN)
}

// watchVPNs keeps track of which adapter each VPN has.
func (m *Manager) watchVPNs() {
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		if usesVPNs(m.Config()) {
			m.noteVPNs(findVPNs())
		}
		select {
		case <-m.ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (m *Manager) noteVPNs(list []vpn.VPN) {
	devs, names := map[string]string{}, map[string]string{}
	var apart []string
	for _, v := range list {
		if !config.IsVPN(v.ID) {
			continue
		}
		names[v.ID] = v.Name
		if v.Only {
			apart = append(apart, v.Devs...)
			if name, ok := strings.CutPrefix(v.ID, "wg:"); ok {
				apart = append(apart, name) // it may come on any moment
			}
		}
		if v.On && len(v.Devs) > 0 {
			devs[v.ID] = v.Devs[0]
		}
	}
	m.mu.Lock()
	changed := !maps.Equal(m.vpnDevs, devs)
	m.vpnDevs, m.vpnNames, m.vpnApart = devs, names, apart
	m.mu.Unlock()
	if changed {
		config.SetAdapters(devs)
		m.poke()
	}
}

// ForgetNetwork removes what leads through a network that another program has
// deleted.
func (m *Manager) ForgetNetwork(id string) error {
	if !config.IsVPN(id) && !strings.HasPrefix(id, config.SystemPrefix) || id == config.SystemAny {
		return &config.Error{Code: "unknown_network"}
	}
	return m.Update(func(c *config.Config) error {
		c.Bridges = slices.DeleteFunc(c.Bridges, func(b config.Bridge) bool { return b.From == id || b.To == id })
		c.Forwards = slices.DeleteFunc(c.Forwards, func(f config.Forward) bool { return f.Profile == id })
		c.DropNetwork(id)
		return nil
	})
}
