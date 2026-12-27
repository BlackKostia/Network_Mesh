package pocket

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const (
	// nameTTL is short, because a name can move to another network.
	nameTTL    = 30
	dnsTimeout = 6 * time.Second
)

// publicDNS answer inside a network that carries the internet but has no name
// servers of its own. Asking the usual ones would tell the local connection
// which sites the phone opens.
var publicDNS = []netip.AddrPort{netip.MustParseAddrPort("1.1.1.1:53"), netip.MustParseAddrPort("9.9.9.9:53")}

// find looks for a name in the networks. A name that belongs to none of them is
// not ours. The answer is an address of the book, which no other device has.
func (m *Manager) find(ctx context.Context, name string) (ip netip.Addr, ours bool, err error) {
	name = normalize(name)
	m.mu.Lock()
	cfg := m.cfg.clone()
	run := make([]network, len(cfg.Nets))
	for i, n := range cfg.Nets {
		if r := m.running[n.ID]; r != nil {
			run[i] = r.network
		}
	}
	m.mu.Unlock()
	give := func(t target) (netip.Addr, bool, error) {
		if ip := m.book.address(t); ip.IsValid() {
			return ip, true, nil
		}
		return netip.Addr{}, true, errNoName
	}
	in := func(i int, host string) (netip.Addr, bool, error) {
		n := cfg.Nets[i]
		for _, d := range cfg.Devices {
			if d.Net == n.ID && slug(d.Name, "device") == host {
				return give(target{Net: n.ID, Host: d.Host})
			}
		}
		if run[i] == nil {
			return netip.Addr{}, true, errOffline
		}
		if ip, err := netip.ParseAddr(host); err == nil {
			return give(target{Net: n.ID, Host: ip.String()})
		}
		for _, p := range run[i].status().Peers {
			short, _, _ := strings.Cut(p.Name, ".")
			if host == p.Name || host == short {
				return give(target{Net: n.ID, Node: p.ID})
			}
		}
		if _, err := run[i].lookup(ctx, host); err != nil {
			if errors.Is(err, errOffline) {
				return netip.Addr{}, true, err
			}
			return netip.Addr{}, true, errNoName
		}
		return give(target{Net: n.ID, Host: host})
	}
	if rest, ok := strings.CutSuffix(name, "."+Zone); ok {
		// "nas.home.tsm", also "192.168.1.5.home.tsm".
		if i := strings.LastIndexByte(rest, '.'); i > 0 {
			for j, n := range cfg.Nets {
				if n.Alias == rest[i+1:] {
					return in(j, rest[:i])
				}
			}
			return netip.Addr{}, true, errNoName
		}
		// A name without a dot, such as "nas": the phone adds ".tsm" itself. The
		// first network that has it.
		for j := range cfg.Nets {
			if !cfg.Nets[j].On {
				continue
			}
			for _, d := range cfg.Devices {
				if d.Net == cfg.Nets[j].ID && slug(d.Name, "device") == rest {
					return in(j, rest)
				}
			}
			if run[j] == nil {
				continue
			}
			for _, p := range run[j].status().Peers {
				if short, _, _ := strings.Cut(p.Name, "."); short == rest {
					return in(j, rest)
				}
			}
		}
		return netip.Addr{}, true, errNoName
	}
	best, bits := -1, 0
	for i, n := range cfg.Nets {
		if !n.On {
			continue // another connection of the phone may know the name
		}
		zones := append([]string{n.Suffix}, n.Domains...)
		if run[i] != nil {
			zones = append(zones, run[i].domains()...)
		}
		for _, z := range zones {
			if within(name, z) && len(z) > bits && cfg.mayName(n.ID, z) {
				best, bits = i, len(z)
			}
		}
	}
	if best >= 0 {
		return in(best, name)
	}
	// Devices that others share with a tailnet keep their own full names.
	if within(name, officialZone) {
		for i, n := range cfg.Nets {
			if n.Kind != KindTailscale || run[i] == nil || !official(n.Server) {
				continue
			}
			for _, p := range run[i].status().Peers {
				if p.Name == name {
					return give(target{Net: n.ID, Node: p.ID})
				}
			}
		}
	}
	return netip.Addr{}, false, nil
}

// answer handles one DNS message. It returns nil if there is nothing to say.
func (m *Manager) answer(ctx context.Context, who owner, query []byte, tcp bool) []byte {
	var p dnsmessage.Parser
	head, err := p.Start(query)
	if err != nil || head.Response {
		return nil
	}
	q, err := p.Question()
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, dnsTimeout)
	defer cancel()
	reply := dnsmessage.Header{ID: head.ID, Response: true, OpCode: head.OpCode, RecursionDesired: head.RecursionDesired, RecursionAvailable: true}
	ip, ours, err := m.find(ctx, q.Name.String())
	var body dnsmessage.ResourceBody
	switch {
	case !ours:
		return m.forward(ctx, who, query, tcp, reply, q)
	case errors.Is(err, errOffline):
		reply.RCode = dnsmessage.RCodeServerFailure // it may be there soon
	case err != nil:
		reply.RCode = dnsmessage.RCodeNameError
	case q.Type == dnsmessage.TypeA:
		// Other types get an empty answer, which says that there is only IPv4.
		body = &dnsmessage.AResource{A: ip.As4()}
	}
	return pack(reply, q, body)
}

func pack(h dnsmessage.Header, q dnsmessage.Question, body dnsmessage.ResourceBody) []byte {
	msg := dnsmessage.Message{Header: h, Questions: []dnsmessage.Question{q}}
	if body != nil {
		msg.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class, TTL: nameTTL}, Body: body}}
	}
	out, err := msg.Pack()
	if err != nil {
		return nil
	}
	return out
}

// forward asks about a name of the internet: the network that carries the
// internet, or the phone's usual name servers.
func (m *Manager) forward(ctx context.Context, who owner, query []byte, tcp bool, reply dnsmessage.Header, q dnsmessage.Question) []byte {
	id, r := m.internet(who)
	servers, dial := m.system.servers(), m.dialDirect
	if id != "" {
		if r == nil || !r.exit() {
			reply.RCode = dnsmessage.RCodeServerFailure
			return pack(reply, q, nil)
		}
		if servers, dial = r.servers(), r.dial; len(servers) == 0 {
			servers = publicDNS
		}
		// A program that gets an IPv6 address tries it first. If the network has
		// no way there, it would wait for nothing.
		if q.Type == dnsmessage.TypeAAAA && !carries6(r) {
			return pack(reply, q, nil)
		}
	} else if q.Type == dnsmessage.TypeAAAA && m.carriesAll() && !hasIPv6() {
		return pack(reply, q, nil) // the VPN has IPv6 even when the phone has none
	}
	if out := exchange(ctx, servers, dial, query, tcp); out != nil {
		return out
	}
	reply.RCode = dnsmessage.RCodeServerFailure
	return pack(reply, q, nil)
}

func carries6(n network) bool {
	if t, ok := n.(interface{ exit6(netip.Addr) bool }); ok {
		return t.exit6(netip.IPv6Unspecified())
	}
	return true // an exit node of Tailscale offers both
}

// exchange asks one server after another. The next one starts a little later
// even if the one before is only slow.
func exchange(ctx context.Context, servers []netip.AddrPort, dial dialFunc, query []byte, tcp bool) []byte {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	got := make(chan []byte, len(servers))
	for i, s := range servers {
		go func() {
			select {
			case <-time.After(time.Duration(i) * 700 * time.Millisecond):
				got <- exchangeWith(ctx, dial, s, query, tcp)
			case <-ctx.Done():
				got <- nil
			}
		}()
	}
	var worse []byte
	for range servers {
		select {
		case out := <-got:
			if out == nil {
				continue
			}
			if code := dnsmessage.RCode(out[3] & 15); code == dnsmessage.RCodeSuccess || code == dnsmessage.RCodeNameError {
				return out
			}
			worse = out
		case <-ctx.Done():
			return worse
		}
	}
	return worse
}

func exchangeWith(ctx context.Context, dial dialFunc, server netip.AddrPort, query []byte, tcp bool) []byte {
	network := "udp"
	if tcp {
		network = "tcp"
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	c, err := dial(ctx, network, server)
	if err != nil {
		return nil
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	for try := range 2 { // UDP loses packets, more so on the move
		if writeDNS(c, query, tcp) != nil {
			return nil
		}
		wait := 1500 * time.Millisecond
		if try == 1 || tcp {
			wait = 4 * time.Second
		}
		c.SetReadDeadline(time.Now().Add(wait))
		for {
			out, err := readDNS(c, tcp)
			if err != nil {
				break
			}
			if len(out) >= 12 && out[0] == query[0] && out[1] == query[1] {
				return out
			}
		}
		if tcp || ctx.Err() != nil {
			return nil
		}
	}
	return nil
}

func readDNS(c net.Conn, tcp bool) ([]byte, error) {
	if !tcp {
		b := make([]byte, 65535)
		n, err := c.Read(b)
		return b[:n], err
	}
	var size [2]byte
	if _, err := io.ReadFull(c, size[:]); err != nil {
		return nil, err
	}
	b := make([]byte, binary.BigEndian.Uint16(size[:]))
	_, err := io.ReadFull(c, b)
	return b, err
}

func writeDNS(c net.Conn, b []byte, tcp bool) error {
	if tcp {
		b = append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...)
	}
	_, err := c.Write(b)
	return err
}

// serveDNS answers the questions of one client until it is silent.
func (m *Manager) serveDNS(ctx context.Context, who owner, c net.Conn, tcp bool) {
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	limit := make(chan struct{}, 64)
	for {
		c.SetReadDeadline(time.Now().Add(20 * time.Second))
		q, err := readDNS(c, tcp)
		if err != nil {
			return
		}
		limit <- struct{}{}
		go func() {
			defer func() { <-limit }()
			if out := m.answer(ctx, who, q, tcp); out != nil {
				writeDNS(c, out, tcp) // one Write call each, so answers do not mix
			}
		}()
	}
}
