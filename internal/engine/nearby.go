package engine

import (
	"cmp"
	"context"
	"net"
	"net/netip"
	"regexp"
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
	Kind    string `json:"kind,omitempty"`    // such as phone; see the kinds in clues.go
	Sure    bool   `json:"sure,omitempty"`    // the device itself said what it is
	By      string `json:"by,omitempty"`      // what the kind was taken from
	Maker   string `json:"maker,omitempty"`   // of the device
	Chip    string `json:"chip,omitempty"`    // the maker of only its network adapter
	Model   string `json:"model,omitempty"`   // as the device tells it
	MAC     string `json:"mac,omitempty"`     // its hardware address, if it is really its own
	Virtual bool   `json:"virtual,omitempty"` // that address is given by a VPN that looks like a cable
	Hidden  bool   `json:"hidden,omitempty"`  // its hardware address is made up
	Through bool   `json:"through,omitempty"` // another router or a Wi-Fi repeater, which shows its own hardware address
	Last    int64  `json:"last,omitempty"`    // when it was seen, if it is not now: milliseconds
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
	kept  map[netip.Addr]kept
	many  map[[6]byte]bool // hardware addresses that several devices had at once
	boxes []box            // the routers in the list
}

// box is a router in one of the computer's networks.
type box struct {
	net, ip string
	mac     [6]byte
}

// kept is a device that was seen. The system soon forgets quiet ones, such as
// a phone with a dark screen, but the user still looks for them in the list.
type kept struct {
	neighbor
	at     time.Time
	router [6]byte // of the network, which can change behind the same adapter
}

const keepFor = 12 * time.Hour

// known is what was learned about the device at an address.
type known struct {
	mac   [6]byte
	name  string // from the name server of the network
	told  told
	asked bool // what it is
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

// lanVPN are programs that make a network like a cable one. Its router is only
// an address that the program itself made up.
var lanVPN = regexp.MustCompile(`(?i)^(radmin|hamachi|logmein)`)

// device reports whether a neighbour belongs into the list.
func (n *nearby) device(x neighbor) bool {
	return x.ours() && !(lanVPN.MatchString(x.iface) && slices.Contains(n.gates, x.ip))
}

// keep remembers who is there now, and returns those who were there before.
func (n *nearby) keep(now time.Time) (gone []kept) {
	routers, here := map[string][6]byte{}, map[[6]byte]bool{}
	for _, x := range n.seen {
		if slices.Contains(n.gates, x.ip) {
			routers[x.iface] = x.mac
		}
	}
	if n.kept == nil {
		n.kept, n.many = map[netip.Addr]kept{}, map[[6]byte]bool{}
	}
	for _, x := range n.seen {
		if n.device(x) {
			n.kept[x.ip] = kept{x, n.at, routers[x.iface]}
			if here[x.mac] {
				n.many[x.mac] = true
			}
			here[x.mac] = x.mac != [6]byte{}
		}
	}
	for ip, k := range n.kept {
		if k.at.Equal(n.at) {
			continue
		}
		router, ok := routers[k.iface]
		if here[k.mac] && !n.many[k.mac] || now.Sub(k.at) > keepFor || ok && router != k.router {
			delete(n.kept, ip)
		} else {
			gone = append(gone, k)
		}
	}
	return gone
}

// through finds devices behind a second router or a Wi-Fi repeater. Many of
// those answer for their devices with their own hardware address, so that its
// maker says nothing about the device.
func (n *nearby) through(list []Nearby) {
	mac := func(d *Nearby) (*known, [6]byte) {
		k := n.known[netip.MustParseAddr(d.IP)]
		if k == nil {
			return &known{}, [6]byte{}
		}
		return k, k.mac
	}
	n.boxes = nil
	for _, r := range list {
		if _, m := mac(&r); r.Kind == kRouter && m != [6]byte{} {
			n.boxes = append(n.boxes, box{r.Net, r.IP, m})
		}
	}
	for i := range list {
		d := &list[i]
		k, m := mac(d)
		if n.many[m] && d.Kind != kRouter {
			d.MAC = "" // it is of the router or repeater in between
		}
		if m == [6]byte{} || d.Gateway || d.Name != "" || d.Model != "" || len(k.told.clues) > 0 {
			continue
		}
		d.Through = n.behindLocked(d.Net, d.IP, m)
		if d.Through {
			d.MAC, d.Maker, d.Chip, d.Hidden, d.Kind, d.Sure, d.By = "", "", "", false, "", false, ""
			if k.asked {
				d.Kind, d.By = kPhone, byRouter
			}
		}
	}
}

func (n *nearby) behindLocked(net, ip string, mac [6]byte) bool {
	return n.many[mac] || slices.ContainsFunc(n.boxes, func(r box) bool { return r.net == net && r.ip != ip && sameBox(mac, r.mac) })
}

// behind says the same as through about a device that only a router has named.
func (n *nearby) behind(net, ip string, mac [6]byte) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return mac != [6]byte{} && n.behindLocked(net, ip, mac)
}

// sameBox reports whether two hardware addresses are of one router: they
// follow each other, or differ only in the mark of a made up address.
func sameBox(a, b [6]byte) bool {
	a[0], b[0] = a[0]&^2, b[0]&^2
	diff := int(a[5]) - int(b[5])
	return [5]byte(a[:5]) == [5]byte(b[:5]) && diff >= -4 && diff <= 4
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
		if !n.device(x) {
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
		d := Nearby{Net: config.SystemPrefix + x.iface, IP: x.ip.String(), Gateway: slices.Contains(n.gates, x.ip), Virtual: lanVPN.MatchString(x.iface)}
		describe(&d, k)
		out = append(out, d)
	}
	gone := n.keep(time.Now())
	if len(gone) > 0 {
		addrs := systemAddrs()
		for _, k := range gone {
			if !slices.ContainsFunc(addrs, func(a sysAddr) bool { return a.iface == k.iface && a.prefix.Contains(k.ip) }) {
				continue // the computer is in another network
			}
			d := Nearby{Net: config.SystemPrefix + k.iface, IP: k.ip.String(), Last: k.at.UnixMilli(), Virtual: lanVPN.MatchString(k.iface)}
			describe(&d, n.of(k.neighbor))
			out = append(out, d)
		}
	}
	n.through(out)
	slices.SortFunc(out, func(a, b Nearby) int {
		return cmp.Or(cmp.Compare(a.Net, b.Net), netip.MustParseAddr(a.IP).Compare(netip.MustParseAddr(b.IP)))
	})
	out = slices.Compact(out)
	if len(ask) > 0 {
		go n.name(ask, n.gates)
	}
	return out
}

func (n *nearby) name(list []neighbor, gates []netip.Addr) {
	for _, x := range list {
		name := nameOf(x, gates)
		if name == "" {
			continue
		}
		n.mu.Lock()
		n.of(x).name = name
		n.mu.Unlock()
	}
}

// nameOf asks who is at an address: first the router of the network, which
// knows the names that phones gave when they connected, then the name server of
// the system, which is often somewhere else.
func nameOf(x neighbor, gates []netip.Addr) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	system := make(chan string, 1)
	go func() { system <- firstName(net.DefaultResolver.LookupAddr(ctx, x.ip.String())) }()
	for _, a := range systemAddrs() {
		if a.iface != x.iface || !a.prefix.Contains(x.ip) {
			continue
		}
		if i := slices.IndexFunc(gates, a.prefix.Contains); i >= 0 {
			if name := askName(ctx, netip.AddrPortFrom(gates[i], 53), x.ip); name != "" {
				return name
			}
			break
		}
	}
	return <-system
}

func askName(ctx context.Context, server netip.AddrPort, ip netip.Addr) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	r := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, server.String())
	}}
	return firstName(r.LookupAddr(ctx, ip.String()))
}

func firstName(names []string, _ error) string {
	if len(names) == 0 {
		return ""
	}
	return clean(strings.TrimSuffix(names[0], "."))
}

// smallNet reports whether the devices of a network can be asked one by one.
func smallNet(a sysAddr) bool {
	return a.prefix.Addr().Is4() && a.prefix.Addr().IsPrivate() && a.prefix.Bits() >= 22 && a.prefix.Bits() <= 30 && physical(a.iface, tunnel)
}

// LookNearby finds the devices in the computer's own small networks and asks
// them what they are. It runs only when the user presses the button.
func (m *Manager) LookNearby(ctx context.Context) {
	n := &m.nearby
	n.look.Lock()
	defer n.look.Unlock()
	var asks []*asker
	for _, a := range systemAddrs() {
		if !smallNet(a) {
			continue
		}
		q, err := newAsker(a)
		if err != nil {
			continue
		}
		defer q.close()
		asks = append(asks, q)
		q.all()
		q.wake(nil)
	}
	var seen []neighbor
	var gates []netip.Addr
	var ports sync.WaitGroup
	asked := map[netip.Addr]bool{}
	// A phone with a dark screen can miss several questions.
	for i, start := 0, time.Now(); i == 0 || time.Since(start) < 6*time.Second && ctx.Err() == nil; i++ {
		if i > 0 {
			for _, q := range asks {
				q.wake(asked)
			}
		}
		wait(ctx, 1500*time.Millisecond)
		var near []netip.Addr // the goroutines keep it
		seen, near = neighbors()
		gates = near
		for _, x := range seen {
			for _, q := range asks {
				if x.ours() && x.iface == q.iface && q.prefix.Contains(x.ip) && !asked[x.ip] {
					asked[x.ip] = true
					q.one(x.ip)
					ports.Go(func() { q.ports(ctx, x.ip) })
					ports.Go(func() { n.name([]neighbor{x}, near) })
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
			if x.iface != q.iface || !asked[x.ip] {
				continue
			}
			k := n.of(x)
			k.asked = true
			if t := q.told[x.ip]; t != nil {
				k.told = *t
			}
		}
	}
}

// Seek is the answer about one address that the user expects a device at.
type Seek struct {
	State string   `json:"state"`          // found, silent, other (network) or self
	Nets  []string `json:"nets,omitempty"` // the computer's own, if it is another one
}

// SeekNearby looks for one device longer than LookNearby does, and tells why
// it can't be seen.
func (m *Manager) SeekNearby(ctx context.Context, address string) (Seek, error) {
	ip, err := netip.ParseAddr(strings.TrimSpace(address))
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return Seek{}, &config.Error{Code: "bad_near"}
	}
	n := &m.nearby
	n.look.Lock()
	defer n.look.Unlock()
	var nets []string
	for _, a := range systemAddrs() {
		if !a.prefix.Addr().Is4() || !physical(a.iface, tunnel) {
			continue
		}
		nets = append(nets, a.prefix.Masked().String())
		if a.prefix.Addr() == ip {
			return Seek{State: "self"}, nil
		}
		if !a.prefix.Contains(ip) {
			continue
		}
		q, err := newAsker(a)
		if err != nil {
			return Seek{}, err
		}
		defer q.close()
		for range 10 {
			q.send(netip.AddrPortFrom(ip, 9), nil)
			wait(ctx, time.Second)
			seen, gates := neighbors()
			i := slices.IndexFunc(seen, func(x neighbor) bool { return x.ip == ip && x.iface == a.iface && x.ours() })
			if i < 0 {
				continue
			}
			q.one(ip)
			q.ports(ctx, ip)
			n.name(seen[i:i+1], gates)
			wait(ctx, time.Second)
			q.close()
			n.mu.Lock()
			defer n.mu.Unlock()
			n.at, n.seen, n.gates = time.Now(), seen, gates
			k := n.of(seen[i])
			k.asked = true
			if t := q.told[ip]; t != nil {
				k.told = *t
			}
			return Seek{State: "found"}, nil
		}
		return Seek{State: "silent"}, ctx.Err()
	}
	return Seek{State: "other", Nets: nets}, nil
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
