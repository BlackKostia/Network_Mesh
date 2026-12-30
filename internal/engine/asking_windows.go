package engine

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"sync"
	"syscall"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"network-mesh/internal/netsetup"
	"network-mesh/internal/steer"
)

// askedNames is what is known about questions for names that the service brings.
type askedNames struct {
	mu    sync.Mutex
	state string
	// whose are the names that only programs with rules have asked for, in case
	// Windows asks again by itself.
	whose map[string]string

	servers []netsetup.Server
	at      time.Time
}

const (
	maxWhose = 4096
	// askingTimeout is for both ways together, and less than the service allows
	// before it takes the app for one that hangs.
	askingTimeout = 5 * time.Second
)

func (a *askedNames) set(state string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.state = state
}

func (a *askedNames) get() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state
}

// list leaves out the adapters of VPNs that only chosen programs use: the others
// have no business there, and a server that answers for everything would win.
func (a *askedNames) list(apart []string) []netsetup.Server {
	a.mu.Lock()
	defer a.mu.Unlock()
	// A page asks for dozens of names at once, but a VPN that has just come up
	// must be asked too: Windows remembers that there is no such name.
	if time.Since(a.at) > 200*time.Millisecond {
		a.servers, a.at = netsetup.ServersInOrder(), time.Now()
	}
	return slices.DeleteFunc(slices.Clone(a.servers), func(s netsetup.Server) bool { return slices.Contains(apart, s.Name) })
}

// decide tells whose way a question goes, by the ID of the rule, and whether it may
// go the usual way too. That is so if a program without a rule wants to know the
// same. A name whose program is unknown goes nowhere, unless nobody has noted it at
// all, as with services of Windows.
func (a *askedNames) decide(name string, who []string, ruleOf func(string) (string, bool)) (id string, usual bool) {
	for _, file := range who {
		if x, ok := ruleOf(file); ok {
			id = x // the last one
		} else if file != "" {
			usual = true
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case id != "" && !usual:
		if a.whose == nil || len(a.whose) >= maxWhose {
			a.whose = map[string]string{}
		}
		a.whose[name] = id
	case usual:
		delete(a.whose, name)
	case id == "":
		id = a.whose[name]
		usual = id == "" && len(who) == 0
	}
	return id, usual
}

// answerAsking answers a question that a service of Windows asks for a program.
func (m *Manager) answerAsking(q netsetup.Asking) []byte {
	var p dnsmessage.Parser
	if _, err := p.Start(q.Query); err != nil {
		return nil
	}
	first, err := p.Question()
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(m.ctx, askingTimeout)
	defer cancel()
	g := &m.steering
	id, usual := g.names.decide(steer.Plain(first.Name.String()), q.Who, func(file string) (string, bool) {
		r, ok := g.ruleOf(file)
		return r.id, ok
	})
	var out []byte
	if id != "" {
		if _, ok := m.program(id); !ok { // the rule is gone
			usual = true
		} else {
			out = m.answerProgram(ctx, id, q.Query, q.TCP)
		}
	}
	if usual && !answered(out) {
		if x := askAll(ctx, g.names.list(m.apart()), q.Query, q.TCP, exchangeBy); x != nil {
			out = x
		}
	}
	if out == nil {
		return netsetup.Refuse(q.Query)
	}
	return out
}

// apart lists the adapters of VPNs that are left to chosen programs.
func (m *Manager) apart() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.vpnApart
}

func answered(out []byte) bool {
	if len(out) < 12 {
		return false
	}
	code := dnsmessage.RCode(out[3] & 15)
	return code == dnsmessage.RCodeSuccess || code == dnsmessage.RCodeNameError
}

// exchangeBy asks a server by the adapter that it belongs to.
func exchangeBy(ctx context.Context, index uint32, server netip.Addr, query []byte, tcp bool) []byte {
	network := "udp"
	if tcp {
		network = "tcp"
	}
	return exchangeWith(ctx, func(ctx context.Context) (net.Conn, error) {
		d := net.Dialer{Control: func(_, _ string, rc syscall.RawConn) (err error) {
			if cerr := rc.Control(func(fd uintptr) { err = netsetup.Bind(fd, server.Is4(), index) }); cerr != nil {
				return cerr
			}
			return err
		}}
		return d.DialContext(ctx, network, netip.AddrPortFrom(server, 53).String())
	}, query, tcp)
}

// askAll asks the servers of all adapters, as Windows does itself: a name may
// only be known in one network. Those of the first adapter have a moment before
// the others are asked too. An answer with something in it beats one without.
func askAll(ctx context.Context, servers []netsetup.Server, query []byte, tcp bool, exchange func(context.Context, uint32, netip.Addr, []byte, bool) []byte) (best []byte) {
	const start = 250 * time.Millisecond
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		of  int
		out []byte
	}
	results := make(chan result, len(servers))
	ask := func(i int) {
		var bad []byte
		for _, a := range servers[i].Addrs {
			out := exchange(ctx, servers[i].Index, a, query, tcp)
			if answered(out) {
				results <- result{i, out}
				return
			}
			bad = slices.Concat(out)
		}
		results <- result{i, bad}
	}
	asked, waits := 0, 0
	more := func() {
		if asked < len(servers) {
			go ask(asked)
			asked++
			waits++
		}
	}
	rank := func(b []byte) int {
		switch {
		case !answered(b):
			return 0
		case dnsmessage.RCode(b[3]&15) == dnsmessage.RCodeNameError:
			return 1
		case b[6] == 0 && b[7] == 0:
			// There is such a name, only without this. Windows asks for IPv4 and IPv6
			// at once, and "no such name" to one would end both.
			return 2
		}
		return 3
	}
	more()
	bestOf := len(servers)
	for waits > 0 {
		var next <-chan time.Time
		if asked < len(servers) {
			next = time.After(start)
		}
		select {
		case <-ctx.Done():
			return best
		case <-next:
			more()
		case r := <-results:
			waits--
			switch have, now := rank(best), rank(r.out); {
			case now == 3:
				return r.out
			case now > have || now == have && r.of < bestOf && r.out != nil:
				best, bestOf = slices.Clone(r.out), r.of
			}
			more()
		}
	}
	return best
}
