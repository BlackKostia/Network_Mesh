package engine

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"tailscale.com/net/proxymux"
	"tailscale.com/net/socks5"
	"tailscale.com/types/logger"

	"network-mesh/internal/config"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/owner"
)

// A program with a network of its own starts through the launcher, see package
// programs. It asks here, over a socket in the data directory, what to start.
// On Linux it then hands over a network adapter that only the program has, so
// no connection can go around the rule. Elsewhere, and for programs that Linux
// cannot start that way, it gets the address of a proxy.

// SocketName is the file in the data directory.
const SocketName = "programs.sock"

// Ask is what the launcher sends.
type Ask struct {
	Program string `json:"program"` // ID or name
	Proxy   bool   `json:"proxy"`
	// Adapter comes together with the file descriptor of the adapter.
	Adapter bool `json:"adapter"`
}

// Answer is what it gets back.
type Answer struct {
	Program config.Program `json:"program"`
	Proxy   string         `json:"proxy,omitempty"`
	Error   string         `json:"error,omitempty"`
	Code    string         `json:"code,omitempty"`
}

// programs holds what runs.
type programs struct {
	mu      sync.Mutex
	cnt     map[string]*counters // by program ID
	running map[string]int       // adapters in use
	proxies map[string]*programProxy
	dns     map[string]serversOf // by adapter
}

type programProxy struct {
	ln     net.Listener
	http   *http.Server
	cancel context.CancelFunc
}

type serversOf struct {
	at   time.Time
	list []netip.Addr
}

func (p *programs) counters(id string) *counters {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cnt == nil {
		p.cnt = map[string]*counters{}
	}
	if p.cnt[id] == nil {
		p.cnt[id] = &counters{}
	}
	return p.cnt[id]
}

// ProgramState is a program with its live status.
type ProgramState struct {
	config.Program
	// State is on or waiting: whether its network is there. For a program
	// that is steered it can also be permit (the administrator has to agree),
	// greedy (the WireGuard network in Detail keeps every other way closed),
	// store or unfit (such a program cannot have a rule) and error.
	State   string `json:"state"`
	Detail  string `json:"detail,omitempty"`
	Steered bool   `json:"steered,omitempty"` // it need not be started here
	// Names tells for a steered program that is on whether its questions about
	// names go through its network too: on, or why not, see package netsetup.
	Names   string `json:"names,omitempty"`
	Running int    `json:"running"` // how often it has been started and still runs
	Active  int64  `json:"active"`
	Bytes   int64  `json:"bytes"`
	LastErr string `json:"lastErr,omitempty"`
}

func (m *Manager) programsLocked() []ProgramState {
	out := []ProgramState{}
	for _, p := range m.cfg.Programs {
		s := ProgramState{Program: p, State: "waiting"}
		if sys, ok := systemSide(p.Net, 0); ok {
			if sys.ready() {
				s.State = "on"
			}
		} else if c := m.conns[p.Net]; c != nil {
			if _, ok := c.running(); ok {
				s.State = "on"
			}
		}
		cnt := m.programs.counters(p.ID)
		s.Active, s.Bytes, s.LastErr = cnt.active.Load(), cnt.toPeer.Load()+cnt.toTarget.Load(), cnt.err()
		m.programs.mu.Lock()
		s.Running = m.programs.running[p.ID]
		m.programs.mu.Unlock()
		m.steeredLocked(p, &s)
		out = append(out, s)
	}
	return out
}

// program returns the current rule, so that a change reaches a program that
// already runs. After the rule is deleted, nothing is let through.
func (m *Manager) program(id string) (config.Program, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.cfg.Programs, func(p config.Program) bool { return p.ID == id })
	if i < 0 {
		return config.Program{}, false
	}
	return m.cfg.Programs[i], true
}

// publicDNS answers inside a VPN that has no name servers of its own. The
// computer's usual ones would learn what the program opens.
var publicDNS = []netip.Addr{netip.MustParseAddr("9.9.9.9"), netip.MustParseAddr("1.1.1.1")}

func (m *Manager) serversOf(iface string) []netip.Addr {
	m.programs.mu.Lock()
	s, ok := m.programs.dns[iface]
	m.programs.mu.Unlock()
	if ok && time.Since(s.at) < 30*time.Second {
		return s.list
	}
	s = serversOf{time.Now(), append(netsetup.DNSOf(iface), publicDNS...)}
	m.programs.mu.Lock()
	defer m.programs.mu.Unlock()
	if m.programs.dns == nil {
		m.programs.dns = map[string]serversOf{}
	}
	m.programs.dns[iface] = s
	return s.list
}

// dialProgram connects to host, a name or an address, the way the rule says.
func (m *Manager) dialProgram(ctx context.Context, id, network, host string, port uint16) (net.Conn, error) {
	p, ok := m.program(id)
	if !ok {
		return nil, errNoProgram
	}
	host = normalizeHost(host)
	if iface, ok := config.SystemInterface(p.Net); ok {
		ip, err := netip.ParseAddr(host)
		if err != nil {
			if ip, err = m.lookupThrough(ctx, iface, host); err != nil {
				return nil, err
			}
		}
		return dialThrough(ctx, iface, network, netip.AddrPortFrom(ip.Unmap(), port))
	}
	c := m.conn(p.Net)
	if c == nil {
		return m.outside(ctx, p, network, host, port, ErrOffline)
	}
	conn, err := c.dialSite(ctx, network, m.inProfile(p.Net, host), port)
	if err != nil {
		return m.outside(ctx, p, network, host, port, err)
	}
	return conn, nil
}

// inProfile strips the network's own zone from "nas.work.tsm".
func (m *Manager) inProfile(id, host string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.cfg.Profile(id); p != nil {
		if s, ok := strings.CutSuffix(host, "."+p.Alias+"."+AliasZone); ok {
			return s
		}
	}
	return host
}

// outside connects the usual way if the rule permits it and the address is
// certainly not one of the network.
func (m *Manager) outside(ctx context.Context, p config.Program, network, host string, port uint16, err error) (net.Conn, error) {
	var dns *net.DNSError
	if !p.Direct || !errors.Is(err, ErrNotInNetwork) && !errors.Is(err, ErrOffline) && !errors.As(err, &dns) || m.belongs(p.Net, host) {
		return nil, err
	}
	var ips []netip.Addr
	if ip, perr := netip.ParseAddr(host); perr == nil {
		ips = append(ips, ip.Unmap())
	} else if ips, perr = publicIPs(ctx, host); perr != nil {
		return nil, perr
	}
	slices.SortStableFunc(ips, func(a, b netip.Addr) int { return cmp.Compare(a.Unmap().BitLen(), b.Unmap().BitLen()) })
	var d net.Dialer
	for _, ip := range ips {
		if m.belongs(p.Net, ip.Unmap().String()) {
			return nil, ErrOffline
		}
		c, derr := d.DialContext(ctx, network, netip.AddrPortFrom(ip.Unmap(), port).String())
		if derr == nil {
			return c, nil
		}
		err = derr
	}
	return nil, err
}

// belongs reports whether an address or a name is the network's own, also
// while the network is off.
func (m *Manager) belongs(id, host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		if tailscaleRange.Contains(ip.Unmap()) {
			return true
		}
		c := m.conn(id)
		if c == nil {
			return false
		}
		st, ok := c.running()
		if !ok {
			return false
		}
		p, _ := ownerOf(st, ip.Unmap(), c.profile.AcceptRoutes)
		return p != nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.cfg.Profile(id)
	return !strings.Contains(host, ".") || strings.HasSuffix(host, "."+AliasZone) || p != nil && p.LastSuffix != "" && strings.HasSuffix(host, "."+p.LastSuffix)
}

var tailscaleRange = netip.MustParsePrefix("100.64.0.0/10")

// lookupThrough asks the name servers of an adapter.
func (m *Manager) lookupThrough(ctx context.Context, iface, host string) (netip.Addr, error) {
	name, err := dnsmessage.NewName(host + ".")
	if err != nil {
		return netip.Addr{}, errNoName
	}
	q, err := (&dnsmessage.Message{Header: dnsmessage.Header{ID: uint16(rand.IntN(1 << 16)), RecursionDesired: true}, Questions: []dnsmessage.Question{{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}).Pack()
	if err != nil {
		return netip.Addr{}, err
	}
	var msg dnsmessage.Message
	if out := m.askThrough(ctx, iface, q, false); out == nil || msg.Unpack(out) != nil {
		return netip.Addr{}, fmt.Errorf("%s: no name server answers in %s", host, iface)
	}
	for _, a := range msg.Answers {
		if r, ok := a.Body.(*dnsmessage.AResource); ok {
			return netip.AddrFrom4(r.A), nil
		}
	}
	return netip.Addr{}, fmt.Errorf("%s: %w", host, errNoName)
}

func (m *Manager) askThrough(ctx context.Context, iface string, query []byte, tcp bool) (bad []byte) {
	network := "udp"
	if tcp {
		network = "tcp"
	}
	for _, s := range m.serversOf(iface) {
		out := exchangeWith(ctx, func(ctx context.Context) (net.Conn, error) {
			return dialThrough(ctx, iface, network, netip.AddrPortFrom(s, 53))
		}, query, tcp)
		if out == nil {
			continue
		}
		if code := dnsmessage.RCode(out[3] & 15); code == dnsmessage.RCodeSuccess || code == dnsmessage.RCodeNameError {
			return out
		}
		bad = out
	}
	return bad
}

// answerProgram handles a DNS message of a program.
func (m *Manager) answerProgram(ctx context.Context, id string, query []byte, tcp bool) []byte {
	p, ok := m.program(id)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, dnsTimeout)
	defer cancel()
	if iface, ok := config.SystemInterface(p.Net); ok {
		return m.askThrough(ctx, iface, query, tcp)
	}
	var parse dnsmessage.Parser
	head, err := parse.Start(query)
	if err != nil || head.Response {
		return nil
	}
	q, err := parse.Question()
	if err != nil {
		return nil
	}
	reply := dnsmessage.Header{ID: head.ID, Response: true, OpCode: head.OpCode, RecursionDesired: head.RecursionDesired, RecursionAvailable: true}
	name := normalizeHost(q.Name.String())
	usual := make(chan []byte, 1)
	if p.Direct && !m.belongs(p.Net, name) {
		go func() { usual <- m.forward(ctx, query, tcp, reply, q) }()
	} else {
		usual = nil
	}
	c := m.conn(p.Net)
	if c == nil {
		if usual != nil {
			return <-usual
		}
		reply.RCode = dnsmessage.RCodeServerFailure
		return pack(reply, q, nil, false)
	}
	type found struct {
		ip  netip.Addr
		err error
	}
	own := make(chan found, 1)
	go func() {
		ip, err := c.resolve(ctx, m.inProfile(p.Net, name))
		if err != nil && usual == nil {
			if _, exit := c.wantPrefs(); exit != "" && !errors.Is(err, ErrOffline) {
				var ips []netip.Addr
				if ips, err = c.outsideIPs(ctx, name); err == nil {
					ip = ips[0]
				}
			}
		}
		own <- found{ip, err}
	}()
	var f found
	select {
	case f = <-own:
	case <-ctx.Done():
		f.err = ctx.Err()
	}
	if f.err != nil {
		if usual != nil {
			return <-usual
		}
		reply.RCode = dnsmessage.RCodeNameError
		if errors.Is(f.err, ErrOffline) || errors.Is(f.err, context.DeadlineExceeded) {
			reply.RCode = dnsmessage.RCodeServerFailure
		}
		return pack(reply, q, nil, false)
	}
	var body dnsmessage.ResourceBody
	if q.Type == dnsmessage.TypeA && f.ip.Is4() {
		body = &dnsmessage.AResource{A: f.ip.As4()}
	}
	return pack(reply, q, body, false)
}

var errNoProgram = &config.Error{Code: "not_found"}

// proxyFor opens a proxy whose connections follow the rule of a program.
func (m *Manager) proxyFor(id string) (string, error) {
	m.programs.mu.Lock()
	defer m.programs.mu.Unlock()
	if p := m.programs.proxies[id]; p != nil {
		return p.ln.Addr().String(), nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	if m.programs.cnt == nil {
		m.programs.cnt = map[string]*counters{}
	}
	cnt := cmp.Or(m.programs.cnt[id], &counters{})
	m.programs.cnt[id] = cnt
	ctx, cancel := context.WithCancel(m.ctx)
	socksLn, httpLn := proxymux.SplitSOCKSAndHTTP(owner.Only(ln))
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(ctx, dialTimeout)
		defer cancel()
		host, portStr, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		port, err := net.LookupPort(network, portStr)
		if err != nil {
			return nil, err
		}
		c, err := m.dialProgram(ctx, id, network, host, uint16(port))
		cnt.setErr(err)
		if err != nil {
			return nil, err
		}
		return newCounted(c, cnt), nil
	}
	ss := &socks5.Server{Logf: logger.Discard, Dialer: dial}
	hs := &http.Server{Handler: httpProxy(ctx, nil, 0, dial), ReadHeaderTimeout: 30 * time.Second}
	go ss.Serve(socksLn)
	go hs.Serve(httpLn)
	if m.programs.proxies == nil {
		m.programs.proxies = map[string]*programProxy{}
	}
	m.programs.proxies[id] = &programProxy{ln, hs, cancel}
	return ln.Addr().String(), nil
}

// counted is a connection of a proxy whose traffic the state shows.
type counted struct {
	net.Conn
	cnt  *counters
	once sync.Once
}

func newCounted(c net.Conn, cnt *counters) *counted {
	cnt.total.Add(1)
	cnt.active.Add(1)
	return &counted{Conn: c, cnt: cnt}
}

func (c *counted) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.cnt.toPeer.Add(int64(n))
	return n, err
}

func (c *counted) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.cnt.toTarget.Add(int64(n))
	return n, err
}

func (c *counted) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return c.Close()
}

func (c *counted) Close() error {
	c.once.Do(func() { c.cnt.active.Add(-1) })
	return c.Conn.Close()
}

// servePrograms answers launchers until the engine stops.
func (m *Manager) servePrograms() {
	path := filepath.Join(m.dir, SocketName)
	os.Remove(path) // left behind; the data directory is ours alone
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		log.Printf("programs: %v", err)
		return
	}
	os.Chmod(path, 0o600)
	context.AfterFunc(m.ctx, func() {
		ln.Close()
		m.programs.mu.Lock()
		defer m.programs.mu.Unlock()
		for _, p := range m.programs.proxies {
			p.cancel()
			p.http.Close()
			p.ln.Close()
		}
	})
	for {
		c, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		go m.serveLauncher(c)
	}
}

func (m *Manager) serveLauncher(c *net.UnixConn) {
	defer c.Close()
	defer context.AfterFunc(m.ctx, func() { c.Close() })()
	for {
		line, tun, err := readAsk(c)
		if err != nil {
			return
		}
		var ask Ask
		var ans Answer
		err = json.Unmarshal(line, &ask)
		if err == nil {
			ans, err = m.answerLauncher(ask, tun)
		} else if tun != nil {
			tun.Close()
		}
		if err != nil {
			ans.Error = err.Error()
			var ce *config.Error
			if errors.As(err, &ce) {
				ans.Code = ce.Code
			}
		}
		b, _ := json.Marshal(ans)
		if _, err := c.Write(append(b, '\n')); err != nil {
			return
		}
	}
}

func (m *Manager) answerLauncher(ask Ask, tun io.ReadWriteCloser) (ans Answer, err error) {
	fail := func(err error) (Answer, error) {
		if tun != nil {
			tun.Close()
		}
		return ans, err
	}
	cfg := m.Config()
	i := slices.IndexFunc(cfg.Programs, func(p config.Program) bool { return p.ID == ask.Program })
	if i < 0 {
		i = slices.IndexFunc(cfg.Programs, func(p config.Program) bool { return strings.EqualFold(p.Name, ask.Program) })
	}
	if i < 0 {
		return fail(errNoProgram)
	}
	ans.Program = cfg.Programs[i]
	if ask.Proxy {
		ans.Proxy, err = m.proxyFor(ans.Program.ID)
	}
	if ask.Adapter {
		if tun == nil {
			return fail(errors.New("no adapter"))
		}
		return ans, m.startProgram(ans.Program.ID, tun)
	}
	return ans, err
}

// AskLauncher sends one question to the engine of a data directory.
func AskLauncher(c *net.UnixConn, r *bufio.Reader, ask Ask, send func(b []byte) error) (ans Answer, err error) {
	b, err := json.Marshal(ask)
	if err != nil {
		return ans, err
	}
	if err := send(append(b, '\n')); err != nil {
		return ans, err
	}
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	line, err := r.ReadBytes('\n')
	if err != nil {
		return ans, err
	}
	if err := json.Unmarshal(line, &ans); err != nil {
		return ans, err
	}
	if ans.Code != "" {
		return ans, &config.Error{Code: ans.Code, Detail: ask.Program}
	}
	if ans.Error != "" {
		return ans, errors.New(ans.Error)
	}
	return ans, nil
}
