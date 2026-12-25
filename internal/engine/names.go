package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"network-mesh/internal/config"
	"network-mesh/internal/netsetup"
)

const (
	// nameTTL is short, because a name can move to another network.
	nameTTL    = 30
	dnsTimeout = 4 * time.Second
	// probe starts names that the app itself asks for, to see whether the
	// system's questions arrive here.
	probe = "check-"
)

var errNoName = errors.New("no such name")

// domains are what the system should ask the app about. ts.net covers every
// tailnet, also one that is added later. Networks whose names end differently,
// such as those of Headscale, are listed one by one.
func domains(c config.Config) []string {
	pool, _ := netip.ParsePrefix(c.Settings.PoolNet)
	out := []string{AliasZone, "ts.net", reverseZone(pool)}
	for _, p := range c.Profiles {
		if p.LastSuffix != "" {
			// Also inside ts.net: the longest match wins over another program
			// that wants all of ts.net.
			out = append(out, p.LastSuffix)
		}
	}
	for _, s := range c.Sites {
		if _, err := netip.ParseAddr(s.Host); err != nil && s.AllApps {
			out = append(out, s.Host)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// reverseZone is the domain for turning the addresses of a /16 into names.
func reverseZone(p netip.Prefix) string {
	ip := p.Addr().As4()
	return fmt.Sprintf("%d.%d.in-addr.arpa", ip[1], ip[0])
}

func parseReverse(name string) (netip.Addr, bool) {
	rest, ok := strings.CutSuffix(name, ".in-addr.arpa")
	ip, err := netip.ParseAddr(rest)
	if !ok || err != nil || !ip.Is4() {
		return netip.Addr{}, false
	}
	b := ip.As4()
	slices.Reverse(b[:])
	return netip.AddrFrom4(b), true
}

// lookupName finds the address for a name in the networks. Names that belong
// to none of them are not ours, and the usual name servers answer for them.
func (m *Manager) lookupName(ctx context.Context, name string) (ip netip.Addr, ours bool, err error) {
	name = normalizeHost(name)
	m.mu.Lock()
	cfg, b := m.cfg.Clone(), m.book
	conns := make([]*conn, len(cfg.Profiles))
	for i, p := range cfg.Profiles {
		conns[i] = m.conns[p.ID]
	}
	m.mu.Unlock()
	short, inZone := strings.CutSuffix(name, "."+AliasZone)
	if !cfg.Settings.AllApps || b == nil {
		if inZone {
			err = errNoName // does not exist on the internet
		}
		return netip.Addr{}, inZone, err
	}
	give := func(t target) (netip.Addr, bool, error) {
		if ip := b.address(t); ip.IsValid() {
			return ip, true, nil
		}
		return netip.Addr{}, true, errNoName
	}
	// in looks for host in one network.
	in := func(i int, host string) (netip.Addr, bool, error) {
		p, c := cfg.Profiles[i], conns[i]
		if r, j, ok := reserveIn(&cfg, p.ID, host); ok {
			// Another way may work while this network is off.
			for _, k := range r.Ways[j].Known {
				if id, ok := strings.CutPrefix(k, config.AllowNode); ok {
					return give(target{Net: p.ID, Node: id})
				}
			}
			return give(target{Net: p.ID, Host: host})
		}
		if c == nil {
			return netip.Addr{}, true, ErrOffline
		}
		st, ok := c.running()
		if !ok {
			return netip.Addr{}, true, ErrOffline
		}
		if id, ok := lookupNode(st, host); ok {
			return give(target{Net: p.ID, Node: id})
		}
		if _, err := c.resolve(ctx, host); err != nil {
			return netip.Addr{}, true, errNoName
		}
		return give(target{Net: p.ID, Host: host})
	}
	if inZone {
		if strings.HasPrefix(short, probe) {
			vnet, _ := netip.ParsePrefix(cfg.Settings.VirtualNet)
			return dnsAddr(vnet), true, nil
		}
		if i := strings.LastIndexByte(short, '.'); i > 0 {
			for j, p := range cfg.Profiles {
				if p.Alias == short[i+1:] {
					return in(j, short[:i])
				}
			}
			return netip.Addr{}, true, errNoName
		}
		if r, _, ok := reserveNamed(&cfg, name); ok {
			return give(target{Reserve: r.ID})
		}
		// A name without a dot, such as "nas": the first network that has it.
		for i, c := range conns {
			if c == nil {
				continue
			}
			if st, ok := c.running(); ok {
				if id, ok := lookupNode(st, short); ok {
					return give(target{Net: cfg.Profiles[i].ID, Node: id})
				}
			}
		}
		return netip.Addr{}, true, errNoName
	}
	if _, ok := m.site(name); ok {
		return give(target{Host: name})
	}
	for i, c := range conns {
		if c == nil {
			continue
		}
		if st, ok := c.running(); ok {
			if id, ok := lookupNode(st, name); ok && strings.Contains(name, ".") && speaksFor(cfg.Profiles[i], name) {
				return give(target{Net: cfg.Profiles[i].ID, Node: id})
			}
		}
	}
	if r, i, ok := reserveNamed(&cfg, name); ok && strings.Contains(name, ".") {
		// Its own network is off here, but another way may work.
		return give(target{Net: r.Ways[i].Net, Host: r.Ways[i].Host})
	}
	for i, p := range cfg.Profiles {
		// Another program may be connected to a network that is off here.
		if p.Enabled && p.LastSuffix != "" && strings.HasSuffix(name, "."+p.LastSuffix) {
			return in(i, name)
		}
	}
	return netip.Addr{}, false, nil
}

// nameOf is the opposite of lookupName.
func (m *Manager) nameOf(ip netip.Addr) string {
	m.mu.Lock()
	b := m.book
	m.mu.Unlock()
	t, ok := b.lookup(ip)
	if t.Reserve != "" {
		if r, _, ok := m.reserveOf(t); ok {
			return r.Name + "." + AliasZone
		}
	}
	if !ok || t.Node == "" {
		return t.Host
	}
	if c := m.conn(t.Net); c != nil {
		if st, ok := c.running(); ok {
			if p := nodeByID(st, t.Node); p != nil {
				return normalizeHost(p.DNSName)
			}
		}
	}
	return ""
}

// answer handles one DNS message. It returns nil if there is nothing to say.
func (m *Manager) answer(ctx context.Context, query []byte, tcp bool) []byte {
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
	var body dnsmessage.ResourceBody
	extended := false
	if p.SkipAllQuestions() == nil && p.SkipAllAnswers() == nil && p.SkipAllAuthorities() == nil {
		h, err := p.AdditionalHeader()
		extended = err == nil && h.Type == dnsmessage.TypeOPT
	}
	name := normalizeHost(q.Name.String())
	if ip, ok := parseReverse(name); ok {
		m.mu.Lock()
		pool, _ := netip.ParsePrefix(m.cfg.Settings.PoolNet)
		m.mu.Unlock()
		if !pool.Contains(ip) {
			return m.forward(ctx, query, tcp, reply, q)
		}
		host, err := dnsmessage.NewName(m.nameOf(ip) + ".")
		if err != nil || host.Length < 2 {
			reply.RCode = dnsmessage.RCodeNameError
		} else if q.Type == dnsmessage.TypePTR {
			body = &dnsmessage.PTRResource{PTR: host}
		}
		return pack(reply, q, body, extended)
	}
	ip, ours, err := m.lookupName(ctx, name)
	switch {
	case !ours:
		return m.forward(ctx, query, tcp, reply, q)
	case errors.Is(err, ErrOffline):
		reply.RCode = dnsmessage.RCodeServerFailure // it may be there soon
	case err != nil:
		reply.RCode = dnsmessage.RCodeNameError
	case q.Type == dnsmessage.TypeA:
		// Other types get an empty answer, which says that there is only IPv4.
		body = &dnsmessage.AResource{A: ip.As4()}
	}
	return pack(reply, q, body, extended)
}

func pack(h dnsmessage.Header, q dnsmessage.Question, body dnsmessage.ResourceBody, extended bool) []byte {
	msg := dnsmessage.Message{Header: h, Questions: []dnsmessage.Question{q}}
	if body != nil {
		msg.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class, TTL: nameTTL}, Body: body}}
	}
	if extended { // else the system takes this for a very old name server
		var opt dnsmessage.ResourceHeader
		opt.SetEDNS0(1232, dnsmessage.RCodeSuccess, false)
		msg.Additionals = []dnsmessage.Resource{{Header: opt, Body: &dnsmessage.OPTResource{}}}
	}
	out, err := msg.Pack()
	if err != nil {
		return nil
	}
	return out
}

// forward asks the computer's usual name servers, for example about a public
// address that somebody else has in ts.net.
func (m *Manager) forward(ctx context.Context, query []byte, tcp bool, reply dnsmessage.Header, q dnsmessage.Question) []byte {
	own := netsetup.Applied().DNS
	var bad []byte
	for _, server := range netsetup.Upstreams() {
		if server.String() == own {
			continue
		}
		out := exchange(ctx, server, query, tcp)
		if out == nil {
			continue
		}
		if code := dnsmessage.RCode(out[3] & 15); code == dnsmessage.RCodeSuccess || code == dnsmessage.RCodeNameError {
			return out
		}
		bad = out
	}
	if bad != nil {
		return bad
	}
	reply.RCode = dnsmessage.RCodeServerFailure
	return pack(reply, q, nil, false)
}

func exchange(ctx context.Context, server netip.Addr, query []byte, tcp bool) []byte {
	network := "udp"
	if tcp {
		network = "tcp"
	}
	return exchangeWith(ctx, func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, netip.AddrPortFrom(server, 53).String())
	}, query, tcp)
}

func exchangeWith(ctx context.Context, dial func(context.Context) (net.Conn, error), query []byte, tcp bool) []byte {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	c, err := dial(ctx)
	if err != nil {
		return nil
	}
	defer c.Close()
	deadline, _ := ctx.Deadline()
	c.SetDeadline(deadline)
	if writeDNS(c, query, tcp) != nil {
		return nil
	}
	for {
		out, err := readDNS(c, tcp)
		if err != nil {
			return nil
		}
		if len(out) >= 12 && out[0] == query[0] && out[1] == query[1] {
			return out
		}
	}
}

// publicIPs asks for the public addresses of a name. The system would answer
// with our own address for a site that this app opens for all programs.
func publicIPs(ctx context.Context, host string) (ips []netip.Addr, err error) {
	own := netsetup.Applied().DNS
	if own == "" {
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	}
	err = errNoName
	for _, server := range netsetup.Upstreams() {
		if server.String() == own {
			continue
		}
		r := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, netip.AddrPortFrom(server, 53).String())
		}}
		if ips, err = r.LookupNetIP(ctx, "ip", strings.TrimSuffix(host, ".")+"."); err == nil {
			return ips, nil
		}
	}
	return nil, err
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
func serveDNS(ctx context.Context, c net.Conn, answer func(context.Context, []byte, bool) []byte, tcp bool) {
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
			if out := answer(ctx, q, tcp); out != nil {
				writeDNS(c, out, tcp) // one Write call each, so answers do not mix
			}
		}()
	}
}
