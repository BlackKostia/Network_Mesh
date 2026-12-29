package engine

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"network-mesh/internal/command"
	"network-mesh/internal/config"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/steer"
)

// Windows has one way to the internet for all programs. So while a program has
// a way of its own, everything that leaves the computer arrives here, and the
// engine carries it on: what belongs to such a program through its network, and
// the rest as before. Browsers are not among them. They get a profile and a
// proxy instead, so that the user's usual browser stays as it is.

// steering is the state of that.
type steering struct {
	steer *steer.Steer
	tun   io.Writer
	order netsetup.ProgramsOrder // the last one
	told  time.Time
	// greedy are WireGuard networks that let nothing pass them by.
	greedy []string
	home   homeState
	looked time.Time
	err    error
	names  askedNames

	mu    sync.RWMutex // rules are read for each connection
	rules []steerRule
}

// steerRule sends a program into a network.
type steerRule struct {
	id, path, net string
	tree          string // its folder, if all in it belongs to the program
	index         int    // of the network's adapter, 0 if it is off or not one of the system
	system        bool
}

// programFile returns the .exe file of a rule. It is empty if the rule works
// with a proxy.
func programFile(p config.Program) string {
	words, err := command.Split(p.Command)
	if err != nil {
		return ""
	}
	path, err := exec.LookPath(words[0])
	if err != nil {
		path = words[0] // it may be installed again
	}
	if path, err = filepath.Abs(path); err != nil || command.FamilyOf(path) != command.Other {
		return ""
	}
	return path
}

// fromStore reports whether path only stands for a program of Microsoft Store,
// whose real file has another name with each version.
func fromStore(path string) bool {
	return strings.Contains(strings.ToLower(path), `\windowsapps\`)
}

func steeredPrograms(c config.Config) []netsetup.Program {
	var out []netsetup.Program
	for _, p := range c.Programs {
		path := programFile(p)
		if path != "" && !fromStore(path) && !steer.Stays(path) {
			path = steer.Real(path) // the administrator shall see what it is about
		}
		if path == "" || fromStore(path) || slices.ContainsFunc(out, func(o netsetup.Program) bool { return strings.EqualFold(o.Path, path) }) {
			continue
		}
		_, system := config.SystemInterface(p.Net)
		x := netsetup.Program{Path: path, Guard: system || !p.Direct, Devices: !system}
		if (netsetup.Plan{Programs: []netsetup.Program{x}}).Check() == nil {
			out = append(out, x)
		}
	}
	slices.SortFunc(out, func(a, b netsetup.Program) int { return strings.Compare(a.Path, b.Path) })
	return out
}

// steeredLocked completes the state of a rule.
func (m *Manager) steeredLocked(p config.Program, s *ProgramState) {
	path := programFile(p)
	switch {
	case path == "":
		return // a browser
	case fromStore(path):
		s.State = "store"
		return
	}
	s.Steered, s.Running = true, 0
	if s.Active > 0 {
		s.Running = 1
	}
	have := netsetup.Applied().ProgramsOf(configID(m.dir))
	want := steeredPrograms(config.Config{Programs: []config.Program{p}})
	if _, system := config.SystemInterface(p.Net); s.State == "on" && (system || !p.Direct) {
		s.Names = m.steering.names.get()
	}
	switch {
	case len(want) == 0:
		s.State = "unfit"
	case !coversProgram(have, want[0]):
		s.State = "permit"
	case len(m.steering.greedy) > 0:
		s.State, s.Detail = "greedy", m.steering.greedy[0]
	case m.steering.err != nil:
		s.State, s.LastErr = "error", m.steering.err.Error()
	}
}

func coversProgram(have []netsetup.Program, want netsetup.Program) bool {
	return slices.ContainsFunc(have, func(p netsetup.Program) bool { return p.Path == want.Path && (p.Guard || !want.Guard) })
}

// steerLocked brings the adapter for programs in line with the rules.
func (m *Manager) steerLocked(have netsetup.Plan) {
	g := &m.steering
	if g.steer != nil {
		select {
		case <-g.steer.Done():
			g.steer.Close()
			g.steer = nil
		default:
		}
	}
	programs, shared := have.ProgramsOf(configID(m.dir)), have.HomeOf(configID(m.dir)) != nil && netsetup.HomeWorks
	if len(programs) == 0 && !shared {
		m.homeLocked(false, false)
		if g.steer != nil {
			g.steer.Close()
			g.steer = nil
		}
		g.err, g.greedy = nil, nil
		return
	}
	wanted := steeredPrograms(m.cfg)
	var rules []steerRule
	var ways []string
	for _, p := range m.cfg.Programs {
		w := steeredPrograms(config.Config{Programs: []config.Program{p}})
		if len(w) == 0 || !coversProgram(programs, w[0]) {
			continue
		}
		file := steer.Real(w[0].Path)
		r := steerRule{id: p.ID, path: file, net: p.Net, tree: steer.Tree(file)}
		var iface string
		if iface, r.system = config.SystemInterface(p.Net); r.system {
			if i, err := net.InterfaceByName(iface); err == nil {
				r.index = i.Index
			}
			if !slices.Contains(ways, iface) {
				ways = append(ways, iface)
			}
		}
		rules = append(rules, r)
	}
	m.homeLocked(shared, len(rules) > 0)
	if time.Since(g.looked) > 2*time.Second {
		g.greedy, g.looked = nil, time.Now()
		if len(rules) > 0 || shared {
			g.greedy = netsetup.Greedy()
		}
	}
	if g.steer == nil {
		if g.err = m.openSteerLocked(); g.err != nil {
			return
		}
	}
	g.mu.Lock()
	changed := !slices.Equal(g.rules, rules)
	g.rules = rules
	g.mu.Unlock()
	if changed {
		g.steer.Recheck()
	}
	l, out, copies := g.home.leaving()
	o := netsetup.ProgramsOrder{Ways: ways, Programs: wanted, Idle: len(rules) == 0 && l.vpn == 0 || len(g.greedy) > 0, Home: l.how(), Out: out, Copies: copies, Names: len(rules) > 0 && len(g.greedy) == 0}
	if time.Since(g.told) > 30*time.Second || o.Idle != g.order.Idle || o.Names != g.order.Names || o.Home != g.order.Home || !slices.Equal(o.Out, g.order.Out) || !slices.Equal(o.Copies, g.order.Copies) || !slices.Equal(o.Ways, g.order.Ways) || !slices.Equal(o.Programs, g.order.Programs) {
		if netsetup.OrderPrograms(g.tun, o) {
			g.order, g.told = o, time.Now()
		}
	}
}

func (m *Manager) openSteerLocked() error {
	tun, err := netsetup.OpenPrograms()
	if err != nil {
		return err
	}
	tun = netsetup.Answering(m.steering.home.passed().Apart(tun), m.answerAsking, m.steering.names.set)
	s, err := steer.New(tun, netsetup.ProgramsMTU, m.wayOf, m.steering.ping)
	if err != nil {
		tun.Close()
		return err
	}
	g := &m.steering
	g.steer, g.tun, g.told = s, tun, time.Time{}
	g.names.set("")
	context.AfterFunc(m.ctx, s.Close)
	return nil
}

// ruleOf finds the rule for a running file. The rule for the file itself comes
// before one for everything in its folder.
func (g *steering) ruleOf(file string) (steerRule, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if file == "" {
		return steerRule{}, false
	}
	for _, r := range g.rules {
		if strings.EqualFold(r.path, file) {
			return r, true
		}
	}
	var best steerRule
	for _, r := range g.rules {
		if len(r.path) > len(best.path) && r.tree != "" && steer.Under(r.tree, file) {
			best = r
		}
	}
	return best, best.id != ""
}

// wayOf decides about a new connection of any program.
func (m *Manager) wayOf(network string, src, dst netip.AddrPort) *steer.Way {
	if w, theirs := m.steering.home.wayOf(network, src, dst); theirs {
		return w
	}
	pid := steer.Owner(network, src, dst)
	if w, special := m.steering.home.ofOurs(network, pid, src, dst, 0); special {
		return w
	}
	if pid == 0 && network == "udp" && !sharesInternet() {
		return nil // whose it was cannot be told any more
	}
	g := &m.steering
	file := steer.Path(pid)
	same := func() bool { return true }
	if network == "udp" {
		same = stillOwner(src, dst, pid)
	}
	r, ok := g.ruleOf(file)
	if !ok {
		index := netsetup.Usual(dst.Addr())
		if index == 0 {
			return nil
		}
		if w, special := m.steering.home.ofOurs(network, pid, src, dst, int(index)); special {
			return w
		}
		w := wayThrough(int(index))
		w.Valid = func() bool {
			_, ruled := g.ruleOf(file)
			return !ruled && same() && (network == "tcp" || netsetup.Usual(dst.Addr()) == index)
		}
		return w
	}
	cnt := m.programs.counters(r.id)
	w := &steer.Way{Valid: func() bool { now, ok := g.ruleOf(file); return ok && now == r && same() }}
	w.Dial = func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
		c, err := m.dialProgram(ctx, r.id, "tcp", dst.Addr().String(), dst.Port())
		cnt.setErr(err)
		if err != nil {
			return nil, err
		}
		return newCounted(c, cnt), nil
	}
	w.Listen = func(dst netip.AddrPort) (net.PacketConn, error) {
		if !r.system {
			return newDialed(func(ctx context.Context, to netip.AddrPort) (net.Conn, error) {
				c, err := m.dialProgram(ctx, r.id, "udp", to.Addr().String(), to.Port())
				cnt.setErr(err)
				return c, err
			}, cnt), nil
		}
		if r.index == 0 {
			cnt.setErr(ErrOffline)
			return nil, ErrOffline
		}
		c, err := wayThrough(r.index).Listen(dst)
		cnt.setErr(err)
		if err != nil {
			return nil, err
		}
		cnt.total.Add(1)
		cnt.active.Add(1)
		return &countedPackets{PacketConn: c, cnt: cnt}, nil
	}
	return w
}

// stillOwner reports whether a UDP port belongs to the same process as before.
// Another program may get the port soon after, and must not get its way too.
// Asking for each packet would take too long.
func stillOwner(src, dst netip.AddrPort, pid uint32) func() bool {
	var mu sync.Mutex
	asked, yes := time.Now(), true
	return func() bool {
		mu.Lock()
		defer mu.Unlock()
		if yes && time.Since(asked) > time.Second {
			asked, yes = time.Now(), steer.Owner("udp", src, dst) == pid
		}
		return yes
	}
}

// wayThrough uses one adapter whatever the routes say.
func wayThrough(index int) *steer.Way {
	bind := func(network, _ string, rc syscall.RawConn) (err error) {
		cerr := rc.Control(func(fd uintptr) { err = netsetup.Bind(fd, strings.HasSuffix(network, "4"), uint32(index)) })
		return errors.Join(cerr, err)
	}
	return &steer.Way{
		Dial: func(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
			d := net.Dialer{Control: bind}
			return d.DialContext(ctx, "tcp", dst.String())
		},
		Listen: func(dst netip.AddrPort) (net.PacketConn, error) {
			network := "udp6"
			if dst.Addr().Is4() {
				network = "udp4"
			}
			l := net.ListenConfig{Control: bind}
			return l.ListenPacket(context.Background(), network, ":0")
		},
	}
}

// ping sends one the usual way: Windows does not tell which program has asked
// for it. Those of devices at home go their own way.
func (g *steering) ping(src, dst netip.Addr, data []byte, hops uint8) (netip.Addr, bool, error) {
	index := int(netsetup.Usual(dst))
	if g.home.theirs(src) {
		if index = 0; g.home.link().has(src) {
			index = g.home.link().index()
		}
	} else if l := g.home.link(); l.vpn != 0 && index == l.card {
		index = l.vpn // as in ofOurs
	}
	if l := g.home.link(); l.how() != "" && index == l.card {
		return netip.Addr{}, false, ErrOffline
	}
	i, err := net.InterfaceByIndex(index)
	if err != nil {
		return netip.Addr{}, false, err
	}
	l, err := i.Addrs()
	if err != nil {
		return netip.Addr{}, false, err
	}
	for _, a := range l {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() == dst.Is4() && !p.Addr().IsLinkLocalUnicast() {
			return steer.SendPing(p.Addr(), dst, data, hops)
		}
	}
	return netip.Addr{}, false, ErrOffline
}

// sharesInternet reports whether Windows carries packets of others, such as
// virtual machines, WSL or a phone. They arrive here too and belong to no
// program.
func sharesInternet() bool {
	shares.Lock()
	defer shares.Unlock()
	if time.Since(shares.at) < time.Minute {
		return shares.yes
	}
	shares.at, shares.yes = time.Now(), false
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(m)
	for _, name := range []string{"winnat", "SharedAccess"} {
		s, err := windows.OpenService(m, windows.StringToUTF16Ptr(name), windows.SERVICE_QUERY_STATUS)
		if err != nil {
			continue
		}
		var st windows.SERVICE_STATUS
		if windows.QueryServiceStatus(s, &st) == nil && st.CurrentState == windows.SERVICE_RUNNING {
			shares.yes = true
		}
		windows.CloseServiceHandle(s)
	}
	return shares.yes
}

var shares struct {
	sync.Mutex
	at  time.Time
	yes bool
}
