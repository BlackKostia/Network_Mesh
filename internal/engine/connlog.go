package engine

import (
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"tailscale.com/ipn/ipnstate"

	"network-mesh/internal/config"
)

const maxConnLog = 200

// ConnEntry is one connection through a bridge.
type ConnEntry struct {
	Time   time.Time `json:"time"`
	IP     string    `json:"ip"`
	Device string    `json:"device"` // empty if unknown
	To     string    `json:"to"`     // where in the first network it arrived
	Denied bool      `json:"denied"`
	Error  string    `json:"error,omitempty"`
	// Seconds is how long the connection lasted, or -1 while it is open.
	Seconds float64 `json:"seconds"`
	Bytes   int64   `json:"bytes"`
}

type connRecord struct {
	ConnEntry
	bytes atomic.Int64
}

// gate decides who may use a bridge and remembers who did. It outlives
// restarts of the bridge. A nil gate lets everybody in and remembers nothing.
type gate struct {
	mu      sync.Mutex
	allow   func(netip.Addr) bool   // nil means everybody
	name    func(netip.Addr) string // may be nil
	records []*connRecord
}

func addrOf(a net.Addr) netip.AddrPort {
	if a == nil {
		return netip.AddrPort{}
	}
	p, _ := netip.ParseAddrPort(a.String())
	return netip.AddrPortFrom(p.Addr().Unmap().WithZone(""), p.Port())
}

func (g *gate) set(allow func(netip.Addr) bool, name func(netip.Addr) string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.allow, g.name = allow, name
}

// enter records a connection. It returns nil and false if src is not allowed.
func (g *gate) enter(src, dst netip.AddrPort) (*connRecord, bool) {
	if g == nil {
		return nil, true
	}
	g.mu.Lock()
	allow, name := g.allow, g.name
	g.mu.Unlock()
	r := &connRecord{ConnEntry: ConnEntry{Time: time.Now(), IP: src.Addr().String(), To: dst.String(), Seconds: -1}}
	if name != nil {
		r.Device = name(src.Addr())
	}
	ok := allow == nil || allow(src.Addr())
	if !ok {
		r.Denied, r.Seconds = true, 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if n := len(g.records); !ok && n > 0 && g.records[n-1].Denied && g.records[n-1].IP == r.IP && g.records[n-1].To == r.To {
		g.records[n-1].Time = r.Time // a client that keeps trying must not push out the rest
		return nil, false
	}
	g.records = append(g.records, r)
	if n := len(g.records) - maxConnLog; n > 0 {
		g.records = slices.Delete(g.records, 0, n)
	}
	if !ok {
		return nil, false
	}
	return r, true
}

// permits is enter for a refused connection only. An allowed one is recorded
// later, when the relay starts.
func (g *gate) permits(src, dst netip.AddrPort) bool {
	if g == nil {
		return true
	}
	g.mu.Lock()
	allow := g.allow
	g.mu.Unlock()
	if allow == nil || allow(src.Addr()) {
		return true
	}
	g.enter(src, dst)
	return false
}

func (g *gate) leave(r *connRecord, err error) {
	if g == nil || r == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	r.Seconds = time.Since(r.Time).Seconds()
	if err != nil {
		r.Error = err.Error()
	}
}

// list returns the newest connections first.
func (g *gate) list() []ConnEntry {
	out := []ConnEntry{}
	if g == nil {
		return out
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, r := range slices.Backward(g.records) {
		e := r.ConnEntry
		e.Bytes = r.bytes.Load()
		out = append(out, e)
	}
	return out
}

// peerByIP finds the device that has ip, including devices behind a subnet
// router if the route is known.
func peerByIP(st *ipnstate.Status, ip netip.Addr) *ipnstate.PeerStatus {
	if st == nil {
		return nil
	}
	for _, p := range st.Peer {
		if slices.Contains(p.TailscaleIPs, ip) {
			return p
		}
	}
	return nil
}

// bridgeGate builds the checks of bridge b, whose first network is from, or
// nil for a network of this computer.
func bridgeGate(b config.Bridge, from *conn) (allow func(netip.Addr) bool, name func(netip.Addr) string) {
	peer := func(ip netip.Addr) *ipnstate.PeerStatus {
		if from == nil {
			return nil
		}
		st, _ := from.snapshot()
		return peerByIP(st, ip)
	}
	name = func(ip netip.Addr) string {
		if p := peer(ip); p != nil {
			short, _, _ := strings.Cut(normalizeHost(p.DNSName), ".")
			return short
		}
		return ""
	}
	if len(b.Allow) == 0 {
		return nil, name
	}
	var nodes []string
	var nets []netip.Prefix
	for _, a := range b.Allow {
		if id, ok := strings.CutPrefix(a, config.AllowNode); ok {
			nodes = append(nodes, id)
		} else if p, err := netip.ParsePrefix(a); err == nil {
			nets = append(nets, p)
		}
	}
	return func(ip netip.Addr) bool {
		if slices.ContainsFunc(nets, func(p netip.Prefix) bool { return p.Contains(ip) }) {
			return true
		}
		p := peer(ip)
		return p != nil && slices.Contains(nodes, string(p.ID))
	}, name
}

// BridgeLog returns the recent connections of a bridge, newest first.
func (m *Manager) BridgeLog(id string) []ConnEntry {
	m.mu.Lock()
	g := m.gates[id]
	m.mu.Unlock()
	return g.list()
}

func (m *Manager) gateLocked(id string) *gate {
	if m.gates[id] == nil {
		m.gates[id] = &gate{}
	}
	return m.gates[id]
}
