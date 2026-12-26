package engine

import (
	"cmp"
	"context"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"network-mesh/internal/config"
)

// Nearby is a device that the computer has talked to in one of its own
// networks, such as Wi-Fi.
type Nearby struct {
	Net     string `json:"net"`
	IP      string `json:"ip"`
	Name    string `json:"name,omitempty"`
	Gateway bool   `json:"gateway,omitempty"`
	Kind    string `json:"kind,omitempty"`   // such as phone; see the kinds in clues.go
	Sure    bool   `json:"sure,omitempty"`   // the device itself said what it is
	By      string `json:"by,omitempty"`     // what the kind was taken from
	Maker   string `json:"maker,omitempty"`  // of the device
	Chip    string `json:"chip,omitempty"`   // the maker of only its network adapter
	Model   string `json:"model,omitempty"`  // as the device tells it
	Hidden  bool   `json:"hidden,omitempty"` // its hardware address is made up
}

type neighbor struct {
	iface string
	ip    netip.Addr
	mac   [6]byte // zeros if the system did not tell
}

type nearby struct {
	look  sync.Mutex // held while devices are asked
	mu    sync.Mutex
	at    time.Time
	seen  []neighbor
	gates []netip.Addr
	known map[netip.Addr]*known
}

// known is what was learned about the device at an address.
type known struct {
	mac  [6]byte
	name string // from the name server of the network
	told told
}

// of returns what is known about a device. An address may get a new owner.
func (n *nearby) of(x neighbor) *known {
	k := n.known[x.ip]
	if k != nil && k.mac == x.mac {
		return k
	}
	if n.known == nil {
		n.known = map[netip.Addr]*known{}
	}
	k = &known{mac: x.mac}
	n.known[x.ip] = k
	return k
}

// ours reports whether a neighbour is a device in a cable or Wi-Fi network.
func (x neighbor) ours() bool {
	return physical(x.iface, tunnel) && x.ip.Is4() && !x.ip.IsMulticast() && !x.ip.IsLinkLocalUnicast() && x.ip.As4()[3] != 255
}

// list returns what was seen, and looks up new names for the next time.
func (n *nearby) list() []Nearby {
	n.mu.Lock()
	defer n.mu.Unlock()
	if time.Since(n.at) > neighborsFor {
		n.at = time.Now()
		n.seen, n.gates = neighbors()
	}
	out := []Nearby{}
	var ask []neighbor
	for _, x := range n.seen {
		if !x.ours() {
			continue
		}
		k := n.known[x.ip]
		if k == nil || k.mac != x.mac {
			if len(ask) == 32 {
				k = &known{mac: x.mac}
			} else {
				k = n.of(x)
				ask = append(ask, x)
			}
		}
		d := Nearby{Net: config.SystemPrefix + x.iface, IP: x.ip.String(), Gateway: slices.Contains(n.gates, x.ip)}
		describe(&d, k)
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b Nearby) int {
		return cmp.Or(cmp.Compare(a.Net, b.Net), netip.MustParseAddr(a.IP).Compare(netip.MustParseAddr(b.IP)))
	})
	out = slices.Compact(out)
	if len(ask) > 0 {
		go n.name(ask)
	}
	return out
}

func (n *nearby) name(list []neighbor) {
	for _, x := range list {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		names, _ := net.DefaultResolver.LookupAddr(ctx, x.ip.String())
		cancel()
		if len(names) == 0 {
			continue
		}
		n.mu.Lock()
		n.of(x).name = clean(strings.TrimSuffix(names[0], "."))
		n.mu.Unlock()
	}
}

// LookNearby finds the devices in the computer's own small networks and asks
// them what they are. It runs only when the user presses the button.
func (m *Manager) LookNearby(ctx context.Context) {
	n := &m.nearby
	n.look.Lock()
	defer n.look.Unlock()
	var asks []*asker
	for _, a := range systemAddrs() {
		if !a.prefix.Addr().Is4() || !a.prefix.Addr().IsPrivate() || a.prefix.Bits() < 22 || a.prefix.Bits() > 30 || !physical(a.iface, tunnel) {
			continue
		}
		q, err := newAsker(a)
		if err != nil {
			continue
		}
		defer q.close()
		asks = append(asks, q)
		q.all()
		q.wake()
	}
	var seen []neighbor
	var gates []netip.Addr
	var ports sync.WaitGroup
	asked := map[netip.Addr]bool{}
	for i := range 2 { // a phone that saves power can miss the first question
		if i > 0 {
			for _, q := range asks {
				q.wake()
			}
		}
		wait(ctx, 1500*time.Millisecond)
		seen, gates = neighbors()
		for _, x := range seen {
			for _, q := range asks {
				if x.ours() && x.iface == q.iface && q.prefix.Contains(x.ip) && !asked[x.ip] {
					asked[x.ip] = true
					q.one(x.ip)
					ports.Go(func() { q.ports(ctx, x.ip) })
				}
			}
		}
	}
	wait(ctx, 2500*time.Millisecond)
	ports.Wait()
	for _, q := range asks {
		q.close()
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	n.at, n.seen, n.gates = time.Now(), seen, gates
	for _, q := range asks {
		for _, x := range seen {
			// A device that sleeps now keeps what it told before.
			if t := q.told[x.ip]; t != nil && x.iface == q.iface {
				n.of(x).told = *t
			}
		}
	}
}

func wait(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// parseMAC also takes the short form of macOS, such as 0:1b:2:3:4:5.
func parseMAC(s string) (mac [6]byte) {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == ':' || r == '-' })
	if len(parts) != 6 {
		return
	}
	for i, p := range parts {
		b, err := strconv.ParseUint(p, 16, 8)
		if err != nil {
			return [6]byte{}
		}
		mac[i] = byte(b)
	}
	return
}
