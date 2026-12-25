package pocket

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

var (
	errOffline = errors.New("network is not connected")
	errNotIn   = errors.New("address is not in this network")
	errNoName  = errors.New("no such name")
	errNoExit  = errors.New("network does not lead to the internet")
)

// States of a network. The UI knows them by these names.
const (
	stOff      = "off"
	stStarting = "starting"
	stLogin    = "login"    // the user must open Status.URL
	stApproval = "approval" // somebody must let the phone in
	stNoAnswer = "noanswer" // the server does not answer; still trying
	stOn       = "on"
	stError    = "error" // needs a change by the user
)

// Peer is a device that a network itself tells about.
type Peer struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"` // full, if there is a full one
	IPs    []string `json:"ips"`
	OS     string   `json:"os,omitempty"`
	Online bool     `json:"online"`
	Exit   bool     `json:"exit,omitempty"`
}

// Status is what a running network says about itself.
type Status struct {
	State string   `json:"state"`
	Error string   `json:"error,omitempty"`
	Code  string   `json:"code,omitempty"` // the UI explains it
	URL   string   `json:"url,omitempty"`
	IPs   []string `json:"ips"`
	Peers []Peer   `json:"peers"`
	// Self is how others in the network find the phone, if there is something
	// to tell, such as the ZeroTier address to approve.
	Self string `json:"self,omitempty"`
}

// network is one running network of any kind. After close it is never used
// again.
type network interface {
	status() Status
	// routes are what the phone should send into the VPN because of it. They
	// never hold everything: exit says whether that is possible.
	routes() []netip.Prefix
	// owns returns the length of the prefix that leads to ip, or -1.
	owns(ip netip.Addr) int
	dial(ctx context.Context, network string, dst netip.AddrPort) (net.Conn, error)
	lookup(ctx context.Context, host string) (netip.Addr, error)
	ping(ctx context.Context, ip netip.Addr) error
	exit() bool
	// servers are the name servers inside the network.
	servers() []netip.AddrPort
	// domains are names that the network answers for.
	domains() []string
	// moved says that the phone has changed to another connection.
	moved()
	logLines() []string
	close()
}

const maxLog = 200

// journal keeps the last lines for the "Log" window.
type journal struct {
	mu    sync.Mutex
	lines []string
}

func (j *journal) logf(format string, a ...any) {
	line := time.Now().Format("15:04:05 ") + strings.TrimSpace(fmt.Sprintf(format, a...))
	j.mu.Lock()
	defer j.mu.Unlock()
	if n := len(j.lines); n > 0 && j.lines[n-1][9:] == line[9:] {
		return
	}
	j.lines = append(j.lines, line)
	if n := len(j.lines) - maxLog; n > 0 {
		j.lines = slices.Delete(j.lines, 0, n)
	}
}

func (j *journal) logLines() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.lines)
}

// longest returns the length of the most specific prefix with ip, or -1.
// Everything together, such as 0.0.0.0/0, does not count.
func longest(list []netip.Prefix, ip netip.Addr) int {
	best := -1
	for _, p := range list {
		if p.Bits() > 0 && p.Contains(ip) {
			best = max(best, p.Bits())
		}
	}
	return best
}

// everything reports whether the list covers all IPv4 addresses, also in the
// two halves that some programs write.
func everything(list []netip.Prefix) bool {
	low, high := netip.MustParsePrefix("0.0.0.0/1"), netip.MustParsePrefix("128.0.0.0/1")
	return slices.ContainsFunc(list, func(p netip.Prefix) bool { return p.Addr().Is4() && p.Bits() == 0 }) ||
		slices.Contains(list, low) && slices.Contains(list, high)
}

// specific leaves out what stands for the whole internet.
func specific(list []netip.Prefix) []netip.Prefix {
	var out []netip.Prefix
	for _, p := range list {
		if p = p.Masked(); p.Bits() > 1 && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// tunnel is what WireGuard, OpenVPN and ZeroTier have in common: packets go
// through a stack of the phone's own in that network.
type tunnel struct {
	journal
	u  *ustack
	mu sync.Mutex
	// These change with every new configuration.
	addrs, nets []netip.Prefix // nets may hold 0.0.0.0/0
	dns         []netip.AddrPort
	names       []string
}

func (t *tunnel) apply(addrs, nets []netip.Prefix, routes []route, dns []netip.AddrPort, names []string) error {
	if err := t.u.setup(addrs, routes); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.addrs, t.nets, t.dns, t.names = addrs, nets, dns, names
	return nil
}

func (t *tunnel) known() []netip.Prefix {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.nets
}

func (t *tunnel) routes() []netip.Prefix { return specific(t.known()) }
func (t *tunnel) owns(ip netip.Addr) int { return longest(specific(t.known()), ip) }
func (t *tunnel) exit() bool             { return everything(t.known()) }

func (t *tunnel) servers() []netip.AddrPort {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.dns
}

func (t *tunnel) domains() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.names
}

func (t *tunnel) ips() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := []string{}
	for _, a := range t.addrs {
		out = append(out, a.Addr().String())
	}
	return out
}

func (t *tunnel) dial(ctx context.Context, network string, dst netip.AddrPort) (net.Conn, error) {
	if longest(t.known(), dst.Addr()) < 0 && !(t.exit() && dst.Addr().Is4()) && !t.exit6(dst.Addr()) {
		return nil, errNotIn
	}
	return t.u.dial(ctx, network, dst)
}

func (t *tunnel) exit6(ip netip.Addr) bool {
	return ip.Is6() && slices.ContainsFunc(t.known(), func(p netip.Prefix) bool { return p.Addr().Is6() && p.Bits() == 0 })
}

func (t *tunnel) ping(ctx context.Context, ip netip.Addr) error { return t.u.ping(ctx, ip) }

func (t *tunnel) lookup(ctx context.Context, host string) (netip.Addr, error) {
	servers := t.servers()
	if len(servers) == 0 {
		return netip.Addr{}, errNoName
	}
	return askServers(ctx, servers, t.dial, host)
}

type dialFunc = func(ctx context.Context, network string, dst netip.AddrPort) (net.Conn, error)

// askServers finds the address of a name: IPv4 if there is one.
func askServers(ctx context.Context, servers []netip.AddrPort, dial dialFunc, host string) (netip.Addr, error) {
	name, err := dnsmessage.NewName(host + ".")
	if err != nil {
		return netip.Addr{}, errNoName
	}
	last := errNoName
	for _, kind := range []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA} {
		msg := dnsmessage.Message{
			Header:    dnsmessage.Header{ID: uint16(time.Now().UnixNano()), RecursionDesired: true},
			Questions: []dnsmessage.Question{{Name: name, Type: kind, Class: dnsmessage.ClassINET}},
		}
		q, err := msg.Pack()
		if err != nil {
			return netip.Addr{}, err
		}
		out := exchange(ctx, servers, dial, q, false)
		if out == nil {
			last = errors.New("name server does not answer")
			continue
		}
		var got dnsmessage.Message
		if got.Unpack(out) != nil {
			continue
		}
		for _, a := range got.Answers {
			switch b := a.Body.(type) {
			case *dnsmessage.AResource:
				return netip.AddrFrom4(b.A), nil
			case *dnsmessage.AAAAResource:
				return netip.AddrFrom16(b.AAAA).Unmap(), nil
			}
		}
	}
	return netip.Addr{}, last
}
