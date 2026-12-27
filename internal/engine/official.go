package engine

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
)

// Official is what Tailscale's own program or NetBird on this computer tells
// about its network. The engine does not control them, only reads their state.
type Official struct {
	Kind       string    `json:"kind,omitempty"` // "NetBird", or empty for Tailscale
	ControlURL string    `json:"controlURL"`
	Tailnet    string    `json:"tailnet"`
	User       string    `json:"user"`
	Self       string    `json:"self"`
	KeyEnds    time.Time `json:"keyEnds,omitzero"`
	// Names means that the system finds the devices by name.
	Names bool   `json:"names"`
	Peers []Peer `json:"peers"`

	ips []string
}

// askOfficial returns nil if the program is not there or not connected. Tests
// replace it.
var askOfficial = func(ctx context.Context) (*ipnstate.Status, *ipn.Prefs) {
	var c local.Client
	st, err := c.Status(ctx)
	if err != nil {
		return nil, nil
	}
	prefs, err := c.GetPrefs(ctx)
	if err != nil {
		prefs = &ipn.Prefs{}
	}
	return st, prefs
}

type officialClient struct {
	from func(context.Context) *Official
	mu   sync.Mutex
	at   time.Time
	busy bool
	last *Official
}

// get returns what is known, and asks again for the next time.
func (o *officialClient) get() *Official {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.busy && time.Since(o.at) > 4*time.Second {
		o.busy = true
		go o.ask()
	}
	return o.last
}

func (o *officialClient) ask() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	now := o.from(ctx)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.at, o.busy, o.last = time.Now(), false, now
}

func askTailscale(ctx context.Context) *Official { return officialOf(askOfficial(ctx)) }

func officialOf(st *ipnstate.Status, prefs *ipn.Prefs) *Official {
	if st == nil || st.Self == nil || st.BackendState != ipn.Running.String() {
		return nil
	}
	out := &Official{
		ControlURL: prefs.ControlURL, User: st.User[st.Self.UserID].LoginName, Self: normalizeHost(st.Self.DNSName),
		Peers: peersOf(st),
	}
	if st.Self.KeyExpiry != nil {
		out.KeyEnds = *st.Self.KeyExpiry
	}
	if t := st.CurrentTailnet; t != nil {
		out.Tailnet, out.Names = t.Name, t.MagicDNSEnabled && prefs.CorpDNS
	}
	if !prefs.RouteAll { // then it does not use the subnets behind devices
		for i := range out.Peers {
			out.Peers[i].Routes = []string{}
		}
	}
	for _, ip := range st.TailscaleIPs {
		out.ips = append(out.ips, ip.String())
	}
	return out
}

// tell adds it to the network whose adapter has its address.
func (o *Official) tell(nets []SystemNet) {
	if o == nil {
		return
	}
	for i := range nets {
		if slices.ContainsFunc(nets[i].IPs, func(ip string) bool { return slices.Contains(o.ips, ip) }) {
			nets[i].Official = o
			return
		}
	}
}

// tellOfficial adds what the programs of other networks tell.
func (m *Manager) tellOfficial(nets []SystemNet) {
	m.official.get().tell(nets)
	m.netbird.get().tell(nets)
}

// peersOf lists the devices of a network, those that are on first.
func peersOf(st *ipnstate.Status) []Peer {
	out := []Peer{}
	for _, ps := range st.Peer {
		if !ps.ShareeNode && len(ps.TailscaleIPs) > 0 {
			out = append(out, peerOf(st, ps))
		}
	}
	sortPeers(out)
	return out
}

func sortPeers(l []Peer) {
	slices.SortFunc(l, func(a, b Peer) int {
		if a.Online != b.Online {
			if a.Online {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.IPs[0], b.IPs[0]))
	})
}
