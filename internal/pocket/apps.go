package pocket

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

var errOwner = errors.New("nobody knows whose connection this is")

// OwnerFunc asks the phone which programs may have opened a connection of proto,
// "tcp" or "udp". Programs that share a user of Android cannot be told apart, so
// there may be several, and none for a part of Android itself. It reports false
// if the phone does not know.
type OwnerFunc func(proto string, src, dst netip.AddrPort) (apps []string, ok bool)

// owner is what is known about where a connection comes from.
type owner struct {
	src   netip.AddrPort
	apps  []string
	asked bool // whether the phone has been asked, which it is only if there are rules
	ok    bool
}

// ruled returns the program of the owner that has a rule, or "".
func (o owner) ruled(rules map[string]string) string {
	for _, a := range o.apps {
		if rules[a] != "" {
			return a
		}
	}
	return ""
}

// SetOwner gives the way to ask the phone.
func (m *Manager) SetOwner(f OwnerFunc) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.owner = f
}

func (m *Manager) hasRules() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.cfg.Apps) > 0
}

// carriesAll reports whether also what goes the usual way comes through here.
func (m *Manager) carriesAll() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lockdown || len(m.cfg.Apps) > 0
}

// whose finds the owner of a connection.
func (m *Manager) whose(proto string, src, dst netip.AddrPort) owner {
	o := owner{src: src}
	m.mu.Lock()
	rules, ask := len(m.cfg.Apps) > 0, m.owner
	m.mu.Unlock()
	if !rules {
		return o
	}
	o.asked = true
	for try := range 3 {
		if try > 0 {
			time.Sleep(20 * time.Millisecond) // Android may not have noted it yet
		}
		if ask != nil {
			o.apps, o.ok = ask(proto, src, dst)
		}
		if o.ok {
			slices.Sort(o.apps) // the same rule each time
			break
		}
	}
	return o
}

// internetLocked returns the network that carries the internet of a program, or
// "" for the usual way. While there are rules, a connection of an unknown program
// has neither: it might be one that must not go the usual way.
func (m *Manager) internetLocked(who owner) (id string, known bool) {
	if len(m.cfg.Apps) == 0 {
		return m.cfg.Internet, true
	}
	if id := m.cfg.Apps[who.ruled(m.cfg.Apps)]; id != "" {
		return id, true
	}
	return m.cfg.Internet, who.asked && who.ok
}

// life lasts until a program gets another way.
type life struct {
	ctx context.Context
	end context.CancelFunc
}

// lifeLocked is one for each set of programs. The connections that nobody asked
// about share one.
func (m *Manager) lifeLocked(who owner) context.Context {
	key := strings.Join(who.apps, " ")
	l := m.apps[key]
	if l == nil {
		l = &life{}
		l.ctx, l.end = context.WithCancel(m.ctx)
		m.apps[key] = l
	}
	return l.ctx
}

// moveAppsLocked ends the connections of programs that get another way.
func (m *Manager) moveAppsLocked(old, now map[string]string) {
	changed := func(app string) bool { return old[app] != now[app] }
	any := false
	for _, list := range []map[string]string{old, now} {
		for app := range list {
			any = any || changed(app)
		}
	}
	if !any {
		return
	}
	for key, l := range m.apps {
		if key == "" || slices.ContainsFunc(strings.Fields(key), changed) {
			l.end()
			delete(m.apps, key)
		}
	}
}

// sharedUDP lets a program use one port of its own for all whom it talks to, as
// without a VPN. Calls and games find their way to each other only so.
type sharedUDP struct {
	mu    sync.Mutex
	socks map[netip.AddrPort]*sharedSocket // by the program's own address
}

type sharedSocket struct {
	pc    net.PacketConn
	conns map[netip.AddrPort]*sharedConn
}

type sharedConn struct {
	u        *sharedUDP
	s        *sharedSocket
	src, dst netip.AddrPort
	in       chan []byte
	done     chan struct{}
	once     sync.Once
}

func (u *sharedUDP) dial(src, dst netip.AddrPort) (net.Conn, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	s := u.socks[src]
	if s == nil {
		network := "udp4"
		if dst.Addr().Is6() {
			network = "udp6"
		}
		pc, err := net.ListenPacket(network, ":0")
		if err != nil {
			return nil, err
		}
		s = &sharedSocket{pc: pc, conns: map[netip.AddrPort]*sharedConn{}}
		u.socks[src] = s
		go s.read(u)
	}
	c := &sharedConn{u: u, s: s, src: src, dst: dst, in: make(chan []byte, 64), done: make(chan struct{})}
	if s.conns[dst] != nil { // the one before is just ending
		s.conns[dst].shut()
	}
	s.conns[dst] = c
	return c, nil
}

func (s *sharedSocket) read(u *sharedUDP) {
	b := make([]byte, 65535)
	for {
		n, from, err := s.pc.ReadFrom(b)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(10 * time.Millisecond) // one of them does not answer
			continue
		}
		a := from.(*net.UDPAddr).AddrPort()
		a = netip.AddrPortFrom(a.Addr().Unmap().WithZone(""), a.Port())
		u.mu.Lock()
		c := s.conns[a]
		u.mu.Unlock()
		if c == nil {
			continue
		}
		select {
		case c.in <- slices.Clone(b[:n]):
		default: // as any network that is too full
		}
	}
}

func (c *sharedConn) Read(b []byte) (int, error) {
	select {
	case p := <-c.in:
		return copy(b, p), nil
	case <-c.done:
		return 0, io.EOF
	}
}

func (c *sharedConn) Write(b []byte) (int, error) {
	return c.s.pc.WriteTo(b, net.UDPAddrFromAddrPort(c.dst))
}

// The gateway sets no deadlines on this side.
func (c *sharedConn) SetDeadline(time.Time) error      { return nil }
func (c *sharedConn) SetReadDeadline(time.Time) error  { return nil }
func (c *sharedConn) SetWriteDeadline(time.Time) error { return nil }
func (c *sharedConn) LocalAddr() net.Addr              { return c.s.pc.LocalAddr() }
func (c *sharedConn) RemoteAddr() net.Addr             { return net.UDPAddrFromAddrPort(c.dst) }

func (c *sharedConn) shut() { c.once.Do(func() { close(c.done) }) }

func (c *sharedConn) Close() error {
	c.u.mu.Lock()
	defer c.u.mu.Unlock()
	c.shut()
	if c.s.conns[c.dst] == c {
		delete(c.s.conns, c.dst)
	}
	if len(c.s.conns) == 0 && c.u.socks[c.src] == c.s {
		delete(c.u.socks, c.src)
		c.s.pc.Close()
	}
	return nil
}

// ProcOwner finds the user of a connection in the lists of the kernel, or -1.
// Android up to 9 lets programs read them, and has no other way.
func ProcOwner(proto string, src, dst netip.AddrPort) int {
	uid := -1
	for _, file := range []string{proto, proto + "6"} {
		f, err := os.Open("/proc/net/" + file)
		if err != nil {
			continue
		}
		s := bufio.NewScanner(f)
		for s.Scan() {
			w := strings.Fields(s.Text())
			if len(w) < 8 {
				continue
			}
			local, ok1 := procAddr(w[1])
			remote, ok2 := procAddr(w[2])
			id, err := strconv.Atoi(w[7])
			if !ok1 || !ok2 || err != nil || local.Port() != src.Port() {
				continue
			}
			mine := local.Addr() == src.Addr()
			if mine && remote == dst {
				f.Close()
				return id
			}
			// A UDP program may talk to many without saying so before.
			if proto == "udp" && (mine || local.Addr().IsUnspecified()) && remote.Port() == 0 {
				uid = id
			}
		}
		f.Close()
	}
	return uid
}

// procAddr reads "0100007F:0050": words of four bytes in the order of the
// processor, which is little-endian on every Android.
func procAddr(s string) (netip.AddrPort, bool) {
	host, port, _ := strings.Cut(s, ":")
	b, err := hex.DecodeString(host)
	p, err2 := strconv.ParseUint(port, 16, 16)
	if err != nil || err2 != nil || len(b)%4 != 0 {
		return netip.AddrPort{}, false
	}
	for i := 0; i < len(b); i += 4 {
		slices.Reverse(b[i : i+4])
	}
	ip, ok := netip.AddrFromSlice(b)
	return netip.AddrPortFrom(ip.Unmap(), uint16(p)), ok
}
