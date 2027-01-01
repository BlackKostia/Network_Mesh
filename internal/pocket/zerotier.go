package pocket

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"gvisor.dev/gvisor/pkg/tcpip/header"

	"network-mesh/internal/vault"
	"network-mesh/internal/zt"
)

// ztHub shares the phone's one ZeroTier node between all its ZeroTier networks.
type ztHub struct {
	dir  string
	mu   sync.Mutex
	node *zt.Node
	uses int
	journal
	vault  *vault.Vault
	secret *ztSecret
}

func (h *ztHub) get() (*zt.Node, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.node == nil {
		s, err := openZTSecret(h.vault, h.dir)
		if err != nil {
			return nil, secretError(err)
		}
		n, err := zt.New(filepath.Join(h.dir, "zerotier"), s, h.logf)
		if err != nil {
			return nil, err
		}
		h.secret = s
		n.Moved(localIPs())
		h.node = n
	}
	h.uses++
	return h.node, nil
}

func (h *ztHub) put() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.uses--; h.uses == 0 {
		h.node.Close()
		h.node = nil
	}
}

// ztNet is one running ZeroTier network. ZeroTier carries Ethernet frames, so
// its stack asks for the MAC addresses of its neighbors too.
type ztNet struct {
	tunnel
	hub     *ztHub
	node    *zt.Node
	id      uint64
	changed func()
	cancel  context.CancelFunc
	configs chan zt.Config

	smu   sync.Mutex
	mac   uint64
	state string
	code  string
	since time.Time
}

const broadcast = 0xffffffffffff

func macOf(v uint64) net.HardwareAddr {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], v)
	return b[2:]
}

func macValue(b []byte) uint64 {
	var v [8]byte
	copy(v[2:], b[:6])
	return binary.BigEndian.Uint64(v[:])
}

// ztMAC is the address that ZeroTier gives this node in the network, as
// MAC::fromAddress in its source does.
func ztMAC(node, id uint64) uint64 {
	first := byte(id&0xfe) | 0x02
	if first == 0x52 { // QEMU's
		first = 0x32
	}
	m := uint64(first)<<40 | node
	for i := range 5 {
		m ^= (id >> (8 * (i + 1)) & 0xff) << (8 * (4 - i))
	}
	return m
}

func startZeroTier(n Net, hub *ztHub, changed func()) (*ztNet, error) {
	if !zt.Supported {
		return nil, bad("no_zerotier")
	}
	id, err := strconv.ParseUint(n.NetworkID, 16, 64)
	if err != nil {
		return nil, bad("bad_zerotier")
	}
	node, err := hub.get()
	if err != nil {
		return nil, err
	}
	self, _ := strconv.ParseUint(node.Address(), 16, 64)
	z := &ztNet{hub: hub, node: node, id: id, changed: changed, configs: make(chan zt.Config, 16), mac: ztMAC(self, id), state: stStarting, since: time.Now()}
	if z.u, err = newUstack(2800, macOf(z.mac)); err != nil {
		hub.put()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	z.cancel = cancel
	go z.watch(ctx)
	go z.write()
	err = node.Join(id, zt.Port{
		Config: func(c zt.Config) { // in the middle of a call of the node, so only take note
			select {
			case z.configs <- c:
			case <-ctx.Done():
			}
		},
		Frame: z.frame,
	})
	if err != nil {
		z.close()
		return nil, err
	}
	return z, nil
}

// frame takes what arrives from the network.
func (z *ztNet) frame(src, dst uint64, kind uint16, data []byte) {
	b := make([]byte, header.EthernetMinimumSize+len(data))
	copy(b, macOf(dst))
	copy(b[6:], macOf(src))
	binary.BigEndian.PutUint16(b[12:], kind)
	copy(b[14:], data)
	z.u.inject(b, 0) // the Ethernet header says what is inside
}

func (z *ztNet) write() {
	for {
		b := z.u.next()
		if b == nil {
			return
		}
		if len(b) > header.EthernetMinimumSize {
			z.node.Send(z.id, macValue(b[6:12]), macValue(b), binary.BigEndian.Uint16(b[12:]), b[14:])
		}
	}
}

func (z *ztNet) watch(ctx context.Context) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case c := <-z.configs:
			z.configure(c)
		case <-tick.C:
		}
		z.smu.Lock()
		state, late := z.state, time.Since(z.since) > 20*time.Second
		z.smu.Unlock()
		if state == stStarting && late {
			z.set(stNoAnswer, "")
		} else if state == stOn && !z.node.Online() && late {
			z.set(stNoAnswer, "offline")
		} else if state == stNoAnswer && z.node.Online() && len(z.ips()) > 0 {
			z.set(stOn, "")
		}
	}
}

func (z *ztNet) configure(c zt.Config) {
	z.logf("%s %s, addresses %v, networks %v", c.Status, c.Name, c.Addrs, c.Routes)
	switch c.Status {
	case "ok":
	case "denied":
		z.set(stApproval, "zt_approve")
		return
	case "notfound":
		z.set(stError, "zt_notfound")
		return
	case "sso":
		z.set(stError, "zt_sso")
		return
	case "requesting":
		return
	default:
		z.set(stError, "zt_"+c.Status)
		return
	}
	var nets []netip.Prefix
	var routes []route
	for _, r := range c.Routes {
		if r.Dst.Bits() < 0 {
			continue
		}
		via := r.Via
		if via.IsUnspecified() || slices.ContainsFunc(c.Addrs, func(a netip.Prefix) bool { return a.Addr() == via }) {
			via = netip.Addr{}
		}
		if !reachable(r.Dst, via) {
			z.logf("the route to %v through %v is left out", r.Dst, via)
			continue
		}
		nets = append(nets, r.Dst.Masked())
		routes = append(routes, route{r.Dst.Masked(), via})
	}
	for _, a := range c.Addrs {
		if !slices.Contains(nets, a.Masked()) && !a.IsSingleIP() {
			nets = append(nets, a.Masked())
			routes = append(routes, route{dst: a.Masked()})
		}
	}
	var dns []netip.AddrPort
	for _, ip := range c.DNS {
		dns = append(dns, netip.AddrPortFrom(ip, 53))
	}
	var names []string
	if d := normalize(c.Domain); validDomain(d) {
		names = []string{d}
	}
	if err := z.apply(c.Addrs, nets, routes, dns, names); err != nil {
		z.set(stError, err.Error())
		return
	}
	// Others find the phone by asking for its address, IPv4 with ARP and IPv6
	// with neighbor discovery.
	z.node.Subscribe(z.id, broadcast, 0)
	for _, a := range c.Addrs {
		if a.Addr().Is4() {
			ip := a.Addr().As4()
			z.node.Subscribe(z.id, broadcast, binary.BigEndian.Uint32(ip[:]))
		} else {
			ip := a.Addr().As16()
			z.node.Subscribe(z.id, 0x3333ff000000|uint64(ip[13])<<16|uint64(ip[14])<<8|uint64(ip[15]), 0)
		}
	}
	if len(c.Addrs) == 0 {
		z.set(stApproval, "zt_noaddr")
		return
	}
	z.set(stOn, "")
	z.changed() // addresses may be new
}

func (z *ztNet) set(state, code string) {
	z.smu.Lock()
	same := z.state == state && z.code == code
	if z.state != state {
		z.since = time.Now()
	}
	z.state, z.code = state, code
	z.smu.Unlock()
	if !same {
		z.changed()
	}
}

func (z *ztNet) status() Status {
	z.smu.Lock()
	defer z.smu.Unlock()
	return Status{State: z.state, Code: z.code, IPs: z.ips(), Peers: []Peer{}, Self: z.node.Address()}
}

func (z *ztNet) moved() {} // the hub does it once for all networks

func (h *ztHub) moved() {
	h.mu.Lock()
	n := h.node
	h.mu.Unlock()
	if n != nil {
		n.Moved(localIPs())
	}
}

func (z *ztNet) logLines() []string {
	return append(z.hub.journal.logLines(), z.tunnel.logLines()...)
}

func (z *ztNet) close() {
	z.cancel()
	z.node.Leave(z.id)
	z.u.shut()
	z.hub.put()
}
