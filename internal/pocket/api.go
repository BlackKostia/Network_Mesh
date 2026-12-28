package pocket

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/netip"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"tailscale.com/net/tsaddr"

	"network-mesh/internal/zt"
)

// NetState is a network as the UI shows it, without its secrets.
type NetState struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Alias    string   `json:"alias"`
	Kind     string   `json:"kind"`
	Server   string   `json:"server,omitempty"`
	On       bool     `json:"on"`
	Exit     string   `json:"exit,omitempty"`
	CanExit  bool     `json:"canExit"` // can carry the internet
	Networks []string `json:"networks"`
	In       int64    `json:"in"`
	Out      int64    `json:"out"`
	Status
	Peers []PeerState `json:"peers"`
}

// PeerState is a device with the address and the name that work on the phone.
type PeerState struct {
	Peer
	Addr string `json:"addr"`
	DNS  string `json:"dns"`
}

// DeviceState is a device that the user has added.
type DeviceState struct {
	Device
	Addr string `json:"addr"`
	DNS  string `json:"dns"`
}

// Conflict is a range that two networks claim. The first one has it.
type Conflict struct {
	First  string `json:"first"`
	Second string `json:"second"` // empty for the Wi-Fi that the phone is in
	Range  string `json:"range"`
}

// State is everything that the UI shows.
type State struct {
	On         bool              `json:"on"`
	Nets       []NetState        `json:"nets"`
	Devices    []DeviceState     `json:"devices"`
	Internet   string            `json:"internet"`
	Skip       []string          `json:"skip"`
	Apps       map[string]string `json:"apps"`
	Conflicts  []Conflict        `json:"conflicts"`
	Offline    bool              `json:"offline"` // the phone itself has no connection
	PrivateDNS string            `json:"privateDNS,omitempty"`
	ZeroTier   bool              `json:"zerotier"` // this build has it
	VPN        bool              `json:"vpn"`      // the phone sends its traffic here
	Secrets    Secrets           `json:"secrets"`
}

// State returns a snapshot.
func (m *Manager) State() State {
	sys := m.system.get()
	m.mu.Lock()
	defer m.mu.Unlock()
	s := State{On: m.cfg.On, Internet: m.cfg.Internet, Skip: m.cfg.Skip, Apps: maps.Clone(m.cfg.Apps), Nets: []NetState{}, Devices: []DeviceState{}, Conflicts: []Conflict{},
		Offline: sys.Default == "", PrivateDNS: sys.PrivateDNS, ZeroTier: zt.Supported, VPN: m.gate.tun.Load() != nil, Secrets: m.secretsLocked()}
	for _, n := range m.cfg.Nets {
		x := NetState{ID: n.ID, Name: n.Name, Alias: n.Alias, Kind: n.Kind, Server: n.Server, On: n.On, Exit: n.Exit, Networks: []string{}, Peers: []PeerState{}}
		x.Status = Status{State: stOff, IPs: []string{}}
		if n.On && m.cfg.On {
			x.State = stStarting
		}
		if r := m.running[n.ID]; r != nil {
			x.Status = r.status()
			x.CanExit = r.exit()
			for _, p := range r.routes() {
				if !tailscales(p) {
					x.Networks = append(x.Networks, p.String())
				}
			}
			for _, p := range x.Status.Peers {
				short, _, _ := strings.Cut(p.Name, ".")
				addr := m.book.address(target{Net: n.ID, Node: p.ID})
				x.Peers = append(x.Peers, PeerState{p, addr.String(), slug(short, "device") + "." + n.Alias + "." + Zone})
			}
		} else if f := m.failed[n.ID]; f != nil && n.On && m.cfg.On {
			x.State = stError
			var e *Error
			if errors.As(f.err, &e) {
				x.Code, x.Error = e.Code, e.Detail
			} else {
				x.Error = f.err.Error()
			}
		}
		if t := m.totals[n.ID]; t != nil {
			x.In, x.Out = t.in.Load(), t.out.Load()
		}
		x.Status.Peers = nil
		s.Nets = append(s.Nets, x)
	}
	for _, d := range m.cfg.Devices {
		x := DeviceState{Device: d}
		if n := m.cfg.net(d.Net); n != nil {
			x.Addr = m.book.address(target{Net: d.Net, Host: d.Host}).String()
			x.DNS = slug(d.Name, "device") + "." + n.Alias + "." + Zone
		}
		s.Devices = append(s.Devices, x)
	}
	s.Conflicts = m.conflictsLocked()
	return s
}

func tailscales(p netip.Prefix) bool {
	return p == tsaddr.CGNATRange() || p == tsaddr.TailscaleULARange()
}

func (m *Manager) conflictsLocked() []Conflict {
	out := []Conflict{}
	type claim struct {
		id string
		p  netip.Prefix
	}
	var seen []claim
	for _, n := range m.cfg.Nets {
		for _, p := range m.kept[n.ID] {
			if tailscales(p) {
				continue
			}
			for _, o := range seen {
				if o.id != n.ID && o.p.Overlaps(p) {
					out = append(out, Conflict{o.id, n.ID, p.String()})
				}
			}
			seen = append(seen, claim{n.ID, p})
		}
	}
	for _, l := range m.system.local() {
		for _, o := range seen {
			if o.p.Overlaps(l) && o.p.Bits() >= l.Bits() {
				out = append(out, Conflict{o.id, "", o.p.String()})
			}
		}
	}
	return out
}

// Guess is what the app thinks that a text is.
type Guess struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	NetworkID string `json:"networkID,omitempty"`
	Login     bool   `json:"login,omitempty"` // asks for a name and a password
	Internet  bool   `json:"internet,omitempty"`
}

// guess recognizes a file, or a text from a QR code.
func guess(name, text string) (Guess, error) {
	g := Guess{Name: strings.TrimSuffix(strings.TrimSuffix(filepath.Base(name), ".conf"), ".ovpn")}
	if g.Name == "." || g.Name == "/" {
		g.Name = ""
	}
	t := strings.TrimSpace(text)
	if ztRE.MatchString(strings.ToLower(t)) {
		g.Kind, g.NetworkID = KindZeroTier, strings.ToLower(t)
		return g, nil
	}
	if strings.Contains(strings.ToLower(t), "[interface]") {
		c, err := parseWireGuard(text)
		g.Kind = KindWireGuard
		for _, p := range c.peers {
			g.Internet = g.Internet || everything(p.allowed)
			if host, _, ok := strings.Cut(p.endpoint, ":"); g.Name == "" && ok {
				g.Name = host
			}
		}
		return g, err
	}
	c, err := parseOpenVPN(text)
	if err != nil {
		var e *Error
		if errors.As(err, &e) && e.Code == "not_openvpn" {
			return g, bad("unknown_file")
		}
		return g, err
	}
	g.Kind, g.Login = KindOpenVPN, c.login && c.options.Authentication.Username == ""
	if g.Name == "" {
		g.Name = c.options.Transport.Remotes[0].Host
	}
	return g, nil
}

// Call is the one door for the app's Kotlin side and its pages: a method and its
// arguments as JSON. The answer is {"ok":…} or {"error":{"code":…}}.
func (m *Manager) Call(method, args string) string {
	v, err := m.call(method, []byte(args))
	out := map[string]any{"ok": v}
	if err != nil {
		var e *Error
		if !errors.As(err, &e) {
			e = &Error{"failed", err.Error()}
		}
		out = map[string]any{"error": e}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return `{"error":{"code":"failed"}}`
	}
	return string(b)
}

func (m *Manager) call(method string, args []byte) (any, error) {
	var a struct {
		ID, Net, Node, Host, Name, Text, Key string
		On, Moved                            bool
		IDs                                  []string
	}
	if len(args) > 0 && method != "system" && method != "saveNet" && method != "saveDevice" {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, bad("bad_request")
		}
	}
	edit := func(f func(n *Net) error) error {
		return m.Update(func(c *Config) error {
			n := c.net(a.ID)
			if n == nil {
				return bad("unknown_network")
			}
			return f(n)
		})
	}
	switch method {
	case "state":
		return m.State(), nil
	case "findUpdate": // name is the version that runs
		return m.updates.check(m.ctx, a.Name)
	case "update":
		return m.updates.state(), nil
	case "stacks": // what everything waits for, when a check on a phone gets stuck
		b := make([]byte, 1<<20)
		return string(b[:runtime.Stack(b, true)]), nil
	case "power":
		return nil, m.Update(func(c *Config) error { c.On = a.On; return nil })
	case "system":
		var s System
		if err := json.Unmarshal(args, &s); err != nil {
			return nil, bad("bad_request")
		}
		if m.system.set(s) {
			adopt(s)
			m.Moved()
		}
		return nil, nil
	case "lockdown":
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.lockdown != a.On {
			m.lockdown = a.On
			m.poke()
		}
		return nil, nil
	case "screen":
		asleep.Store(!a.On)
		if a.On {
			m.mu.Lock()
			for _, r := range m.running {
				if t, ok := r.network.(*tsNet); ok {
					t.nudge()
				}
			}
			m.mu.Unlock()
		}
		return nil, nil
	case "guess":
		return guess(a.Name, a.Text)
	case "getNet":
		c := m.Config()
		if n := c.net(a.ID); n != nil {
			return n, nil
		}
		return nil, bad("unknown_network")
	case "saveNet":
		var n struct {
			Net
			Key string `json:"key"` // a one-time key, never stored
		}
		if err := json.Unmarshal(args, &n); err != nil {
			return nil, bad("bad_request")
		}
		if n.ID == "" {
			n.ID, n.On = newID(), true
		}
		if n.Key != "" {
			m.mu.Lock()
			m.keys[n.ID] = strings.TrimSpace(n.Key)
			m.mu.Unlock()
		}
		return n.ID, m.Update(func(c *Config) error {
			if old := c.net(n.ID); old != nil {
				n.Suffix = old.Suffix
				*old = n.Net
			} else {
				c.Nets = append(c.Nets, n.Net)
			}
			return nil
		})
	case "setNet":
		return nil, edit(func(n *Net) error { n.On = a.On; return nil })
	case "removeNet":
		m.forget(a.ID)
		return nil, m.Update(func(c *Config) error {
			if c.net(a.ID) == nil {
				return bad("unknown_network")
			}
			c.Nets = slices.DeleteFunc(c.Nets, func(n Net) bool { return n.ID == a.ID })
			c.Devices = slices.DeleteFunc(c.Devices, func(d Device) bool { return d.Net == a.ID })
			if c.Internet == a.ID {
				c.Internet = ""
			}
			// The page has told the user that they go as usual again.
			maps.DeleteFunc(c.Apps, func(_, id string) bool { return id == a.ID })
			m.wipe[a.ID] = true
			if !slices.ContainsFunc(c.Nets, func(n Net) bool { return n.Kind == KindZeroTier }) {
				m.dropClosedIdentity()
			}
			return nil
		})
	case "logout":
		m.forget(a.ID)
		return nil, edit(func(n *Net) error {
			n.On, n.Exit, n.Suffix = false, "", ""
			m.wipe[a.ID] = true
			return nil
		})
	case "order":
		return nil, m.Update(func(c *Config) error {
			place := func(id string) int {
				if i := slices.Index(a.IDs, id); i >= 0 {
					return i
				}
				return len(a.IDs)
			}
			slices.SortStableFunc(c.Nets, func(x, y Net) int { return place(x.ID) - place(y.ID) })
			return nil
		})
	case "saveDevice":
		var d Device
		if err := json.Unmarshal(args, &d); err != nil {
			return nil, bad("bad_request")
		}
		return nil, m.Update(func(c *Config) error {
			for i := range c.Devices {
				if d.ID != "" && c.Devices[i].ID == d.ID {
					c.Devices[i] = d
					return nil
				}
			}
			d.ID = newID()
			c.Devices = append(c.Devices, d)
			return nil
		})
	case "removeDevice":
		return nil, m.Update(func(c *Config) error {
			c.Devices = slices.DeleteFunc(c.Devices, func(d Device) bool { return d.ID == a.ID })
			return nil
		})
	case "internet":
		// For Tailscale and Headscale, node is the device that leads out.
		return nil, m.Update(func(c *Config) error {
			if a.ID != "" {
				if err := c.leadOut(a.ID, a.Node); err != nil {
					return err
				}
			}
			c.Internet = a.ID
			return nil
		})
	case "app":
		// How the program id goes: through the network net, outside the VPN, or
		// like everything else when net is empty.
		return nil, m.Update(func(c *Config) error {
			delete(c.Apps, a.ID)
			c.Skip = slices.DeleteFunc(c.Skip, func(s string) bool { return s == a.ID })
			switch a.Net {
			case "":
			case outside:
				c.Skip = append(c.Skip, a.ID)
			default:
				if err := c.leadOut(a.Net, a.Node); err != nil {
					return err
				}
				c.Apps[a.ID] = a.Net
			}
			return nil
		})
	case "log":
		m.mu.Lock()
		r, f := m.running[a.ID], m.failed[a.ID]
		m.mu.Unlock()
		lines := []string{}
		if r != nil {
			lines = append(lines, r.logLines()...)
		} else if f != nil {
			lines = append(lines, f.err.Error())
		}
		return lines, nil
	case "ping":
		return m.pingDevice(a.Net, a.Node, normalize(a.Host))
	}
	return nil, bad("bad_request", method)
}

// outside stands for "without the VPN" where a program's network is asked for.
const outside = "outside"

// leadOut prepares a network for carrying the internet. For Tailscale and
// Headscale, node is the device that leads out.
func (c *Config) leadOut(id, node string) error {
	n := c.net(id)
	if n == nil {
		return bad("unknown_network")
	}
	if n.Kind == KindTailscale {
		if node == "" {
			return bad("no_exit")
		}
		n.Exit = node
	}
	return nil
}

// forget tells the server of a network that the phone leaves, as far as that is
// possible.
func (m *Manager) forget(id string) {
	m.mu.Lock()
	r := m.running[id]
	m.mu.Unlock()
	if r != nil {
		if t, ok := r.network.(*tsNet); ok {
			t.logout()
		}
	}
}

// pingDevice returns the time to a device in milliseconds.
func (m *Manager) pingDevice(id, node, host string) (float64, error) {
	m.mu.Lock()
	r := m.running[id]
	m.mu.Unlock()
	if r == nil {
		return 0, bad("offline")
	}
	ctx, cancel := context.WithTimeout(r.ctx, 6*time.Second)
	defer cancel()
	ip, err := resolve(ctx, r.network, target{Net: id, Node: node, Host: host})
	if err != nil {
		return 0, bad("no_name", host)
	}
	var last error
	for range 2 { // the first packet may only wake the network up
		start := time.Now()
		if last = r.network.ping(ctx, ip); last == nil {
			return float64(time.Since(start).Microseconds()) / 1000, nil
		}
		if ctx.Err() != nil {
			break
		}
	}
	return 0, bad("no_answer")
}
