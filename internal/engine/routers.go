package engine

import (
	"cmp"
	"context"
	"errors"
	"log"
	"maps"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"network-mesh/internal/config"
	"network-mesh/internal/home"
	"network-mesh/internal/router"
	"network-mesh/internal/vault"
)

// RouterGroup is the devices, such as those of children, that are without
// internet by a timetable.
type RouterGroup struct {
	On      bool     `json:"on"`
	From    string   `json:"from"` // such as 22:00
	To      string   `json:"to"`   // on the next day if it is not later than From
	Days    []int    `json:"days"` // on which it begins, 0 is Sunday
	Devices []string `json:"devices"`
	// New covers devices that the user has not seen yet, because a phone can
	// change its address.
	New bool `json:"new"`
}

// savedRouter is what routers.json holds. Devices are named by their hardware
// address.
type savedRouter struct {
	ID    string       `json:"id"`
	Name  string       `json:"name"`
	Net   string       `json:"net"`           // the computer's network in which it is
	MAC   string       `json:"mac,omitempty"` // of the router; without it, nothing signs in
	Model string       `json:"model,omitempty"`
	Login router.Login `json:"login"`
	// Secret is the password as it is in the file, see secrets.go.
	Secret vault.Text  `json:"secret,omitzero"`
	Group  RouterGroup `json:"group"`

	Known map[string]string `json:"known"` // devices that are not new, with the user's names
	// Pauses are those that the user has made. A zero time has no end.
	Pauses map[string]time.Time `json:"pauses"`
	// Skips are devices that have internet in spite of the timetable.
	Skips map[string]time.Time `json:"skips"`
	Rules []RouterRule         `json:"rules,omitempty"`
	// Applied is what this program has blocked in the router.
	Applied map[string]applied `json:"applied"`
	Sending *sending           `json:"sending,omitempty"`
	VPN     *routerVPN         `json:"vpn,omitempty"`
	// Journal is there while the router keeps a journal of sites for this
	// program, and says how it was before.
	Journal *string `json:"journal,omitempty"`
	// JournalOn means that the router has said that it does. Without that, it
	// may or may not.
	JournalOn bool `json:"journalOn,omitempty"`
}

type applied struct {
	Undo  string    `json:"undo,omitempty"`
	Until time.Time `json:"until,omitzero"`
}

// routers is not part of the configuration, so that passwords don't get into a
// backup.
type routers struct {
	mu    sync.Mutex
	saved []*savedRouter
	live  map[string]*liveRouter
	// These are for tests.
	macs func() (map[netip.Addr]neighbor, []netip.Addr)
	now  func() time.Time
	open func(context.Context, *router.Login) (router.Router, error)
	out  func(ctx context.Context, iface string) string
	// behind reports whether a device is behind a second router, see nearby.
	behind func(net, ip string, mac [6]byte) bool
	home   func() home.State
	ownMAC func(netip.Addr) string
	asleep bool // or about to be
}

// liveRouter is what is not saved about a router.
type liveRouter struct {
	busy    sync.Mutex // one session at a time; routers let in only one administrator
	clients []router.Client
	seen    time.Time // when the clients were read
	state   string    // on, away or error; empty at first
	err     string
	detail  string
	fails   int
	next    time.Time // no try on its own before this
	stopped bool      // until the user does something, or the router may lock itself

	internet string // whether there is any behind the router: yes, no or unknown (empty)
	asked    time.Time
	vpn      *router.VPNState // what the router last said at vpnAt
	vpnAt    time.Time
	journal  time.Time // when to read the journal again
	sought   time.Time // when the program began to look for the devices of the rules
}

const (
	newDevicesEvery = 5 * time.Minute // while the timetable covers new devices
	internetEvery   = 5 * time.Minute // while the user looks at the devices
	outageEvery     = 20 * time.Second
	routerTime      = 50 * time.Second
)

func (m *Manager) loadRouters() error {
	r := &m.routers
	r.live, r.now, r.open = map[string]*liveRouter{}, time.Now, router.Open
	r.out, r.behind = internetBehind, m.nearby.behind
	r.home, r.ownMAC = m.sharedHome, macWith
	r.macs = func() (map[netip.Addr]neighbor, []netip.Addr) {
		list, gates := neighbors()
		out := map[netip.Addr]neighbor{}
		for _, x := range list {
			out[x.ip] = x
		}
		return out, gates
	}
	now, old, err := loadBox(m.dir, "routers", wholeRouters(m.secrets.vault), m.lostFile("routers"))
	if err != nil {
		return err
	}
	if now != nil {
		r.saved = slices.DeleteFunc(*now, func(s *savedRouter) bool { return s == nil })
	}
	if old != nil {
		r.takeOld(m.secrets.vault, *old)
	}
	for _, s := range r.saved {
		s.fill()
	}
	return nil
}

func (s *savedRouter) fill() {
	if s.Known == nil {
		s.Known = map[string]string{}
	}
	if s.Pauses == nil {
		s.Pauses = map[string]time.Time{}
	}
	if s.Skips == nil {
		s.Skips = map[string]time.Time{}
	}
	if s.Applied == nil {
		s.Applied = map[string]applied{}
	}
	s.Group.Days, s.Group.Devices = append([]int{}, s.Group.Days...), append([]string{}, s.Group.Devices...)
}

func (m *Manager) saveRoutersLocked() error {
	v := m.secrets.vault
	list, plain := packRouters(v, m.routers.saved)
	return saveBox(m.dir, "routers", list, plain, wholeRouters(v))
}

func (r *routers) getLocked(id string) (*savedRouter, *liveRouter, error) {
	i := slices.IndexFunc(r.saved, func(s *savedRouter) bool { return s.ID == id })
	if i < 0 {
		return nil, nil, &config.Error{Code: "not_found"}
	}
	if r.live[id] == nil {
		r.live[id] = &liveRouter{}
	}
	return r.saved[i], r.live[id], nil
}

func clock(s string) (h, min int, ok bool) {
	t, err := time.Parse("15:04", s)
	return t.Hour(), t.Minute(), err == nil && len(s) == 5
}

// window returns when the timetable gives the internet back, if it is taken
// now.
func (g RouterGroup) window(now time.Time) (end time.Time, in bool) {
	fh, fm, ok := clock(g.From)
	th, tm, ok2 := clock(g.To)
	if !g.On || !ok || !ok2 {
		return end, false
	}
	for back := range 2 { // it may have begun yesterday
		y, mo, d := now.AddDate(0, 0, -back).Date()
		start := time.Date(y, mo, d, fh, fm, 0, 0, now.Location())
		if g.To <= g.From {
			d++
		}
		stop := time.Date(y, mo, d, th, tm, 0, 0, now.Location())
		if slices.Contains(g.Days, int(start.Weekday())) && !now.Before(start) && now.Before(stop) {
			return stop, true
		}
	}
	return end, false
}

func ownMACs() map[string]bool {
	out := map[string]bool{}
	list, _ := net.Interfaces()
	for _, i := range list {
		if a := router.MAC(i.HardwareAddr.String()); a != "" {
			out[a] = true
		}
	}
	return out
}

// want lists the devices that should have no internet now, and until when.
func (s *savedRouter) want(clients []router.Client, own map[string]bool, now time.Time) map[string]time.Time {
	out := map[string]time.Time{}
	if end, in := s.Group.window(now); in {
		add := func(mac string) {
			if until, skip := s.Skips[mac]; !skip || !now.Before(until) {
				out[mac] = end
			}
		}
		for _, mac := range s.Group.Devices {
			add(mac)
		}
		for _, c := range clients {
			if _, known := s.Known[c.MAC]; s.Group.New && !known {
				add(c.MAC)
			}
		}
	}
	for mac, until := range s.Pauses {
		if !until.IsZero() && !now.Before(until) {
			continue
		}
		if end, ok := out[mac]; !ok || until.IsZero() || until.After(end) {
			out[mac] = until
		}
	}
	for _, x := range s.Rules {
		for _, mac := range x.macs(clients) {
			out[mac] = time.Time{}
		}
	}
	for mac := range out {
		if own[mac] || mac == s.MAC {
			delete(out, mac)
		}
	}
	return out
}

func hostIP(host string) (netip.Addr, bool) {
	if a, err := netip.ParseAddrPort(host); err == nil {
		return a.Addr(), true
	}
	a, err := netip.ParseAddr(host)
	return a, err == nil
}

// here finds the router among the neighbours. The password must not go to
// another device that has the same address in another network.
func (r *routers) here(host string) (neighbor, bool) {
	ip, _ := hostIP(host)
	list, _ := r.macs()
	x, ok := list[ip]
	if !ok || x.mac == [6]byte{} { // the system forgets quiet neighbours
		if c, err := net.DialTimeout("tcp", net.JoinHostPort(ip.String(), "80"), 3*time.Second); err == nil {
			c.Close()
		}
		list, _ = r.macs()
		x, ok = list[ip]
	}
	return x, ok && x.mac != [6]byte{}
}

func (x neighbor) hardware() string { return router.MAC(net.HardwareAddr(x.mac[:]).String()) }

func routerError(err error) error {
	var e *router.Error
	if errors.As(err, &e) {
		return &config.Error{Code: e.Code, Detail: e.Detail}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return &config.Error{Code: "rt_silent"}
	}
	return err
}

// FoundRouter is a router that could be added.
type FoundRouter struct {
	Host   string        `json:"host"`
	Kind   string        `json:"kind"` // empty if it is none that can be controlled
	Traits router.Traits `json:"traits"`
	Kinds  []string      `json:"kinds"`
}

// FindRouter looks what kind of router is at host, or at the way out to the
// internet if host is empty.
func (m *Manager) FindRouter(ctx context.Context, host string) (FoundRouter, error) {
	out := FoundRouter{Host: strings.TrimSpace(host), Kinds: router.Kinds()}
	if out.Host == "" {
		list, gates := m.routers.macs()
		for _, g := range gates {
			if x, ok := list[g]; ok && x.ours() {
				out.Host = g.String()
				break
			}
		}
	}
	if out.Host == "" {
		return out, nil
	}
	if err := routerHost(out.Host); err != nil {
		return out, err
	}
	out.Kind = router.Detect(ctx, out.Host)
	out.Traits, _ = router.TraitsOf(out.Kind)
	return out, nil
}

// routerHost refuses addresses outside the user's own networks.
func routerHost(host string) error {
	if ip, ok := hostIP(host); !ok || !ip.IsPrivate() && !ip.IsLoopback() {
		return &config.Error{Code: "rt_host", Detail: host}
	}
	return nil
}

// RouterInput is a router as the user enters it.
type RouterInput struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	Kind     string `json:"kind"`
	User     string `json:"user"`
	Password string `json:"password"` // empty keeps the old one
}

// SaveRouter signs in to a router and keeps it if that works.
func (m *Manager) SaveRouter(ctx context.Context, in RouterInput) (string, error) {
	r := &m.routers
	in.Host, in.Name = strings.TrimSpace(in.Host), strings.TrimSpace(in.Name)
	if err := routerHost(in.Host); err != nil {
		return "", err
	}
	if _, ok := router.TraitsOf(in.Kind); !ok {
		return "", &config.Error{Code: "rt_kind"}
	}
	if strings.ContainsFunc(in.User+in.Password, unicode.IsControl) { // some routers get them as lines
		return "", &config.Error{Code: "rt_characters"}
	}
	login := router.Login{Kind: in.Kind, Host: in.Host, User: strings.TrimSpace(in.User), Password: in.Password}
	x, near := r.here(in.Host)
	r.mu.Lock()
	var live *liveRouter
	if in.ID != "" {
		s, l, err := r.getLocked(in.ID)
		if err != nil {
			r.mu.Unlock()
			return "", err
		}
		live = l
		if login.Password == "" {
			// The saved password goes only to the router that it is for, and as
			// before: another kind may send it without encryption.
			if in.Host != s.Login.Host || in.Kind != s.Login.Kind {
				r.mu.Unlock()
				return "", &config.Error{Code: "rt_password_new"}
			}
			if !near || x.hardware() != s.MAC {
				r.mu.Unlock()
				return "", &config.Error{Code: "rt_away"}
			}
			if err := s.openLocked(m.secrets.vault); err != nil {
				r.mu.Unlock()
				return "", err
			}
			login.Password, login.HostKey, login.Base = s.Login.Password, s.Login.HostKey, s.Login.Base
		}
		if s.Login.Kind == in.Kind {
			login.Variant = s.Login.Variant
		}
	} else if near && slices.ContainsFunc(r.saved, func(s *savedRouter) bool { return s.Login.Host == in.Host && s.MAC == x.hardware() }) {
		r.mu.Unlock()
		return "", &config.Error{Code: "rt_twice"}
	}
	r.mu.Unlock()
	if !near { // without its hardware address it could not be told from another one later
		return "", &config.Error{Code: "rt_away"}
	}
	if live == nil {
		live = &liveRouter{}
	}
	live.busy.Lock()
	defer live.busy.Unlock()
	ctx, cancel := context.WithTimeout(ctx, routerTime)
	defer cancel()
	c, err := r.open(ctx, &login)
	if err != nil {
		return "", routerError(err)
	}
	clients, err := c.Clients(ctx)
	model := c.Model()
	c.Close()
	if err != nil {
		return "", routerError(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var s *savedRouter
	if in.ID == "" {
		s = &savedRouter{ID: config.NewID(), Group: RouterGroup{From: "22:00", To: "07:00", Days: []int{0, 1, 2, 3, 4}}}
		s.fill()
		for _, c := range clients {
			s.Known[c.MAC] = ""
		}
		r.saved = append(r.saved, s)
	} else if s, _, err = r.getLocked(in.ID); err != nil {
		return "", err
	}
	s.Name, s.Login, s.Model = cmp.Or(in.Name, model, in.Host), login, model
	s.Secret = vault.NewText(login.Password)
	s.MAC, s.Net = x.hardware(), config.SystemPrefix+x.iface
	live.clients, live.seen, live.state, live.err, live.detail = clients, r.now(), "on", "", ""
	live.fails, live.next, live.stopped = 0, time.Time{}, false
	r.live[s.ID] = live
	return s.ID, m.saveRoutersLocked()
}

// RemoveRouter gives the internet back to all devices first. With force, it
// forgets the router even if that fails.
func (m *Manager) RemoveRouter(ctx context.Context, id string, force bool) error {
	r := &m.routers
	r.mu.Lock()
	s, _, err := r.getLocked(id)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	old, rules := s.Group.On, s.Rules
	pauses := maps.Clone(s.Pauses)
	s.Group.On, s.Rules = false, nil
	clear(s.Pauses)
	left := len(s.Applied)
	sends, vpn := s.Sending != nil && s.Sending.Last != nil, s.VPN != nil
	journal := s.Journal != nil || m.visits.of(id) != nil
	r.mu.Unlock()
	// The router stays if it cannot be reached, with all that was wanted of it.
	stays := func(err error) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		s.Group.On, s.Pauses, s.Rules = old, pauses, rules
		if e := m.saveRoutersLocked(); e != nil {
			log.Printf("router: %v", e)
		}
		return &config.Error{Code: "rt_left", Detail: err.Error()}
	}
	if sends || vpn {
		if sends {
			err = m.EndSending(ctx, id)
		}
		if vpn {
			err = errors.Join(err, m.EndRouterVPN(ctx, id))
		}
		if err != nil && !force {
			return stays(err)
		}
	}
	if journal {
		m.visits.leave(id)
		m.familyPage()
		if err := m.tendJournal(ctx, id, true); err != nil && !force {
			return stays(err)
		}
	}
	if left > 0 {
		if err := m.tend(ctx, id, true, false); err != nil && !force {
			return stays(err)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.saved = slices.DeleteFunc(r.saved, func(s *savedRouter) bool { return s.ID == id })
	delete(r.live, id)
	return m.saveRoutersLocked()
}

// LookRouter reads the devices again. With auto, nobody has pressed a button,
// so it does nothing if they were just read or the last try has failed.
func (m *Manager) LookRouter(ctx context.Context, id string, auto bool) error {
	var asking sync.WaitGroup
	asking.Go(func() { m.routers.lookOut(ctx, id, auto) })
	defer asking.Wait()
	if auto {
		m.routers.mu.Lock()
		_, l, err := m.routers.getLocked(id)
		fresh := err == nil && m.routers.now().Sub(l.seen) < 5*time.Minute
		m.routers.mu.Unlock()
		if err != nil || fresh {
			return err
		}
	}
	return m.tend(ctx, id, !auto, true)
}

// lookOut finds out whether a router has internet itself. Only the router that
// is the computer's way out can be judged.
func (r *routers) lookOut(ctx context.Context, id string, auto bool) {
	r.mu.Lock()
	s, l, err := r.getLocked(id)
	if err != nil || auto && !l.asked.IsZero() && r.now().Sub(l.asked) < map[bool]time.Duration{true: outageEvery, false: internetEvery}[l.internet == "no"] {
		r.mu.Unlock()
		return
	}
	l.asked = r.now()
	ip, _ := hostIP(s.Login.Host)
	mac := s.MAC
	r.mu.Unlock()
	said := ""
	if list, gates := r.macs(); slices.Contains(gates, ip) && list[ip].hardware() == mac {
		said = r.out(ctx, list[ip].iface)
	}
	if ctx.Err() != nil { // the window was closed, which says nothing about the router
		return
	}
	r.mu.Lock()
	l.internet = said
	r.mu.Unlock()
}

// internetBehind tries to get out through one adapter, past any VPN. A failure
// counts only if the system itself goes out there: programs such as WireGuard
// for Windows close every other way.
func internetBehind(ctx context.Context, iface string) string {
	if internetBy(ctx, func(ctx context.Context, s string) (net.Conn, error) {
		return dialThrough(ctx, iface, "tcp", netip.MustParseAddrPort(s))
	}) {
		return "yes"
	}
	if slices.ContainsFunc(systemNets(), func(n SystemNet) bool { return n.Name == iface && n.Internet }) {
		return "no"
	}
	return ""
}

// PauseDevices takes the internet from devices until a time, or for good if it
// is zero. If the router does not do it, nothing stays planned.
func (m *Manager) PauseDevices(ctx context.Context, id string, macs []string, until time.Time) error {
	r := &m.routers
	if !until.IsZero() && !until.After(r.now()) {
		return &config.Error{Code: "rt_past"}
	}
	own := ownMACs()
	r.mu.Lock()
	s, _, err := r.getLocked(id)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	old, before := maps.Clone(s.Pauses), maps.Clone(s.Applied)
	for i, mac := range macs {
		if macs[i] = router.MAC(mac); macs[i] == "" || own[macs[i]] || macs[i] == s.MAC {
			s.Pauses = old
			r.mu.Unlock()
			return &config.Error{Code: "rt_own"}
		}
		s.Pauses[macs[i]] = until
		if _, ok := s.Known[macs[i]]; !ok {
			s.Known[macs[i]] = ""
		}
	}
	err = m.saveRoutersLocked()
	r.mu.Unlock()
	if err != nil {
		return err
	}
	if err = m.tend(ctx, id, true, true); err == nil {
		return nil
	}
	var e *config.Error
	ignored := errors.As(err, &e) && e.Code == router.ErrIgnored.Code
	r.mu.Lock()
	for _, mac := range macs {
		if a, done := s.Applied[mac]; done && !ignored && a != before[mac] { // some worked
			continue
		}
		if t, had := old[mac]; had {
			s.Pauses[mac] = t
		} else {
			delete(s.Pauses, mac)
		}
	}
	m.saveRoutersLocked()
	r.mu.Unlock()
	if ignored { // it may have kept a part
		m.tend(ctx, id, true, false)
	}
	return err
}

// ResumeDevices gives the internet back, also if the timetable has taken it or
// somebody has blocked the device in the router itself. If the router can't be
// reached, the program keeps trying.
func (m *Manager) ResumeDevices(ctx context.Context, id string, macs []string) error {
	r := &m.routers
	r.mu.Lock()
	s, l, err := r.getLocked(id)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	end, in := s.Group.window(r.now())
	for _, mac := range macs {
		mac = router.MAC(mac)
		delete(s.Pauses, mac)
		if in {
			s.Skips[mac] = end
		}
		for i, x := range s.Rules {
			if slices.Contains(x.macs(l.clients), mac) {
				s.Rules[i].On = false
			}
		}
		if _, ours := s.Applied[mac]; !ours && slices.ContainsFunc(l.clients, func(c router.Client) bool { return c.MAC == mac && c.Blocked }) {
			s.Applied[mac] = applied{}
		}
	}
	err = m.saveRoutersLocked()
	r.mu.Unlock()
	if err != nil {
		return err
	}
	return m.tend(ctx, id, true, true)
}

// SetRouterGroup saves the group and its timetable.
func (m *Manager) SetRouterGroup(ctx context.Context, id string, g RouterGroup) error {
	_, _, ok := clock(g.From)
	_, _, ok2 := clock(g.To)
	if !ok || !ok2 || g.From == g.To {
		return &config.Error{Code: "rt_time"}
	}
	if g.On && len(g.Days) == 0 {
		return &config.Error{Code: "rt_days"}
	}
	r, own := &m.routers, ownMACs()
	r.mu.Lock()
	s, _, err := r.getLocked(id)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	list := []string{}
	for _, mac := range g.Devices {
		if mac = router.MAC(mac); mac != "" && mac != s.MAC && !own[mac] && !slices.Contains(list, mac) {
			list = append(list, mac)
			if _, ok := s.Known[mac]; !ok {
				s.Known[mac] = ""
			}
		}
	}
	g.Devices, g.Days = list, append([]int{}, g.Days...)
	s.Group = g
	clear(s.Skips) // the new timetable counts from now on
	err = m.saveRoutersLocked()
	r.mu.Unlock()
	if err != nil {
		return err
	}
	return m.tend(ctx, id, true, false)
}

// RouterDevice is what the user says about a device.
type RouterDevice struct {
	ID    string `json:"id"`
	MAC   string `json:"mac"`
	Name  string `json:"name"` // empty for the router's own name for it
	Group bool   `json:"group"`
}

// SetRouterDevice names a device and puts it into the group or out of it. The
// device is no longer new then.
func (m *Manager) SetRouterDevice(ctx context.Context, in RouterDevice) error {
	r := &m.routers
	r.mu.Lock()
	s, _, err := r.getLocked(in.ID)
	mac := router.MAC(in.MAC)
	if err == nil && mac == "" {
		err = &config.Error{Code: "not_found"}
	}
	if err == nil && in.Group && (ownMACs()[mac] || mac == s.MAC) {
		err = &config.Error{Code: "rt_own"}
	}
	if err != nil {
		r.mu.Unlock()
		return err
	}
	s.Known[mac] = strings.TrimSpace(in.Name)
	s.Group.Devices = slices.DeleteFunc(s.Group.Devices, func(x string) bool { return x == mac })
	if in.Group {
		s.Group.Devices = append(s.Group.Devices, mac)
	}
	err = m.saveRoutersLocked()
	r.mu.Unlock()
	if err != nil {
		return err
	}
	return m.tend(ctx, in.ID, true, false)
}

// watchRouters begins and ends pauses in time.
func (m *Manager) watchRouters() {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		m.routers.mu.Lock()
		var ids []string
		for _, s := range m.routers.saved {
			ids = append(ids, s.ID)
		}
		m.routers.mu.Unlock()
		for _, id := range ids {
			// One router that does not answer must not hold up the others.
			go func() {
				m.tend(m.ctx, id, false, false)
				m.tendSending(m.ctx, id)
				m.tendVPN(m.ctx, id)
				m.tendJournal(m.ctx, id, false)
			}()
		}
		select {
		case <-m.ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// signIn opens a saved router. The caller holds its busy lock.
func (m *Manager) signIn(ctx context.Context, s *savedRouter) (router.Router, error) {
	r := &m.routers
	r.mu.Lock()
	err := s.openLocked(m.secrets.vault)
	login, mac := s.Login, s.MAC
	r.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if x, ok := r.here(login.Host); !ok || mac == "" || x.hardware() != mac {
		return nil, &config.Error{Code: "rt_away"}
	}
	c, err := r.open(ctx, &login)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if s.Login.Host == login.Host && s.Login.Password == login.Password {
		old := s.Login
		s.Login.Variant, s.Login.HostKey, s.Login.Base = login.Variant, login.HostKey, login.Base
		if s.Login != old {
			if e := m.saveRoutersLocked(); e != nil {
				log.Printf("router: %v", e)
			}
		}
	}
	return c, nil
}

// tend makes the router do what is wanted now. The user asks for it (by), or
// the clock. It signs in only if there is something to do, because many
// routers sign their owner out then, or with look, to read the devices.
func (m *Manager) tend(ctx context.Context, id string, by, look bool) (err error) {
	r := &m.routers
	r.mu.Lock()
	s, l, err := r.getLocked(id)
	r.mu.Unlock()
	if err != nil {
		return err
	}
	if by {
		l.busy.Lock()
	} else if !l.busy.TryLock() {
		return nil
	}
	defer l.busy.Unlock()

	own := ownMACs()
	r.mu.Lock()
	now := r.now()
	for mac, until := range s.Pauses {
		if !until.IsZero() && !now.Before(until) {
			delete(s.Pauses, mac)
		}
	}
	for mac, until := range s.Skips {
		if !now.Before(until) {
			delete(s.Skips, mac)
		}
	}
	traits, _ := router.TraitsOf(s.Login.Kind)
	want := s.want(l.clients, own, now)
	_, in := s.Group.window(now)
	look = look || in && s.Group.New && now.Sub(l.seen) >= newDevicesEvery || s.seeks() && now.Sub(l.seen) >= l.seekEvery(now)
	todo := func() (block, unblock []string) {
		for mac, until := range want {
			if a, ok := s.Applied[mac]; !ok && (by || !s.absent(mac, l.clients, now)) || ok && traits.Timer && a.Until.Sub(until).Abs() > time.Second {
				block = append(block, mac)
			}
		}
		for mac := range s.Applied {
			if _, ok := want[mac]; !ok {
				unblock = append(unblock, mac)
			}
		}
		slices.Sort(block)
		slices.Sort(unblock)
		return
	}
	block, unblock := todo()
	idle := !look && len(block)+len(unblock) == 0
	if idle || !by && (l.stopped || now.Before(l.next)) {
		r.mu.Unlock()
		return nil
	}
	r.mu.Unlock()

	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if err == nil {
			l.state, l.err, l.detail, l.fails, l.next, l.stopped = "on", "", "", 0, time.Time{}, false
			return
		}
		err = routerError(err)
		var e *config.Error
		l.err, l.detail = "rt_answer", err.Error()
		if errors.As(err, &e) {
			l.err, l.detail = e.Code, e.Detail
		}
		if l.state = "error"; l.err == "rt_away" {
			l.state = "away"
		}
		l.stopped = l.err == router.ErrPassword.Code || l.err == "rt_changed" || l.err == "secret_gone"
		l.fails++
		l.next = r.now().Add(min(15*time.Second<<min(l.fails-1, 5), 5*time.Minute))
		if !by && l.state == "error" && l.fails == 1 {
			log.Printf("router: %v", err)
		}
	}()

	ctx, cancel := context.WithTimeout(ctx, routerTime)
	defer cancel()
	c, err := m.signIn(ctx, s)
	if err != nil {
		return err
	}
	defer c.Close()
	clients, err := c.Clients(ctx)
	if err != nil {
		return err
	}
	keep := func(mac string, a *applied) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if a == nil {
			delete(s.Applied, mac)
		} else {
			s.Applied[mac] = *a
		}
		if e := m.saveRoutersLocked(); e != nil {
			log.Printf("router: %v", e)
		}
	}
	device := func(mac string) router.Client {
		for _, c := range clients {
			if c.MAC == mac {
				return c
			}
		}
		return router.Client{MAC: mac}
	}
	r.mu.Lock()
	l.clients = clients
	if s.hold(clients) {
		if e := m.saveRoutersLocked(); e != nil {
			log.Printf("router: %v", e)
		}
	}
	want = s.want(clients, own, r.now()) // new devices may have come since
	block, unblock = todo()
	for mac := range want { // somebody may have unblocked one in the router
		if _, ours := s.Applied[mac]; ours && device(mac).IP != "" && !device(mac).Blocked && !slices.Contains(block, mac) {
			block = append(block, mac)
		}
	}
	r.mu.Unlock()
	var failed error
	for _, mac := range unblock {
		r.mu.Lock()
		a := s.Applied[mac]
		r.mu.Unlock()
		if e := c.Unblock(ctx, device(mac), a.Undo); e != nil && !errors.Is(e, router.ErrUnknown) {
			failed = cmp.Or(failed, e)
			continue
		}
		keep(mac, nil)
	}
	for _, mac := range block {
		r.mu.Lock()
		a, before := s.Applied[mac]
		r.mu.Unlock()
		undo, e := c.Block(ctx, device(mac), want[mac])
		if e != nil {
			r.mu.Lock()
			later := errors.Is(e, router.ErrUnknown) && s.absent(mac, clients, r.now())
			r.mu.Unlock()
			if later {
				continue
			}
			if failed = cmp.Or(failed, e); !errors.Is(e, router.ErrUnknown) {
				break
			}
			continue
		}
		if !before {
			a.Undo = undo
		}
		a.Until = want[mac]
		keep(mac, &a)
	}
	if len(block)+len(unblock) > 0 {
		if clients, err = c.Clients(ctx); err != nil {
			return cmp.Or(failed, err)
		}
	}
	r.mu.Lock()
	l.clients, l.seen = clients, r.now()
	r.mu.Unlock()
	for _, mac := range block {
		if d := device(mac); failed == nil && d.IP != "" && !d.Blocked {
			failed = router.ErrIgnored
		}
	}
	return failed
}

// RouterState is a router without its password.
type RouterState struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Net      string         `json:"net"`
	Host     string         `json:"host"`
	Kind     string         `json:"kind"`
	User     string         `json:"user"`
	Model    string         `json:"model"`
	Traits   router.Traits  `json:"traits"`
	State    string         `json:"state"` // wait, on, away or error
	Err      string         `json:"err,omitempty"`
	Detail   string         `json:"detail,omitempty"`
	Seen     *time.Time     `json:"seen"` // when the devices were read
	Group    RouterGroup    `json:"group"`
	Rules    []RouterRule   `json:"rules"`
	Clients  []RouterClient `json:"clients"`
	InWindow bool           `json:"inWindow"` // the timetable holds now
	// Internet is whether the router itself has it: yes, no or unknown (empty).
	Internet string `json:"internet,omitempty"`
	// IPv6 is set if the network has it and the router's pauses don't cover it.
	IPv6    bool       `json:"ipv6,omitempty"`
	Sending *Sending   `json:"sending,omitempty"`
	VPN     *RouterVPN `json:"vpn,omitempty"`
}

// RouterClient is a device as the window shows it.
type RouterClient struct {
	MAC    string `json:"mac"`
	IP     string `json:"ip"`
	Name   string `json:"name"`
	Given  string `json:"given,omitempty"` // by the user
	Near   Nearby `json:"near"`            // what follows from the name and the hardware address
	Online bool   `json:"online"`
	// Also are other addresses with the same hardware address. The router can't
	// tell those devices apart, so a pause takes them all.
	Also  []string `json:"also,omitempty"`
	Self  bool     `json:"self,omitempty"` // this computer or the router
	New   bool     `json:"new,omitempty"`
	Group bool     `json:"group,omitempty"`
	// Paused is what should be now, and Blocked what the router last said.
	Paused  bool       `json:"paused,omitempty"`
	Until   *time.Time `json:"until,omitempty"` // no time: until the user ends it
	Blocked bool       `json:"blocked,omitempty"`
	// Rule means that a rule of the user holds for it.
	Rule bool `json:"rule,omitempty"`
}

// hasIPv6 reports whether the computer can use IPv6 on the internet through an
// adapter, and with it probably every device in that network.
func hasIPv6(addrs []sysAddr, iface string) bool {
	return slices.ContainsFunc(addrs, func(a sysAddr) bool {
		ip := a.prefix.Addr()
		return a.iface == iface && ip.Is6() && ip.IsGlobalUnicast() && !ip.IsPrivate()
	})
}

// addressesOf returns where the neighbours in a network with a hardware address
// are. There are several if they are behind a repeater that shows its own.
func addressesOf(near map[netip.Addr]neighbor, in, mac string) (out []string) {
	for _, ip := range slices.SortedFunc(maps.Keys(near), netip.Addr.Compare) {
		if x := near[ip]; config.SystemPrefix+x.iface == in && x.ours() && x.hardware() == mac {
			out = append(out, ip.String())
		}
	}
	return out
}

func (r *routers) states() []RouterState {
	r.mu.Lock()
	empty := len(r.saved) == 0
	r.mu.Unlock()
	out := []RouterState{}
	if empty {
		return out
	}
	own := ownMACs()
	near, _ := r.macs()
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	for _, s := range r.saved {
		_, l, _ := r.getLocked(s.ID)
		x := RouterState{ID: s.ID, Name: s.Name, Net: s.Net, Host: s.Login.Host, Kind: s.Login.Kind, User: s.Login.User, Model: s.Model,
			State: cmp.Or(l.state, "wait"), Err: l.err, Detail: l.detail, Clients: []RouterClient{}, Group: s.Group, Rules: s.rules(l.clients)}
		x.Traits, _ = router.TraitsOf(s.Login.Kind)
		x.Sending, x.VPN = s.sending(r.now()), s.vpn(l, r.now())
		x.Group.Days, x.Group.Devices = slices.Clone(s.Group.Days), slices.Clone(s.Group.Devices)
		_, x.InWindow = s.Group.window(now)
		if !l.seen.IsZero() {
			t := l.seen
			x.Seen = &t
		}
		// The computer can be in the same network by cable or by Wi-Fi.
		if ip, _ := hostIP(s.Login.Host); s.MAC != "" {
			if n, ok := near[ip]; ok && n.hardware() == s.MAC {
				x.Net, x.Internet = config.SystemPrefix+n.iface, l.internet
				x.IPv6 = x.Traits.IPv4 && hasIPv6(systemAddrs(), n.iface)
			}
		}
		want := s.want(l.clients, own, now)
		clients := slices.Clone(l.clients)
		// Devices that matter stay in the list although the router has
		// forgotten them.
		more := slices.Concat(s.Group.Devices, slices.Collect(maps.Keys(s.Pauses)), slices.Collect(maps.Keys(s.Applied)))
		slices.Sort(more)
		for _, mac := range slices.Compact(more) {
			if !slices.ContainsFunc(clients, func(c router.Client) bool { return c.MAC == mac }) {
				clients = append(clients, router.Client{MAC: mac})
			}
		}
		for _, c := range clients {
			given, seen := s.Known[c.MAC]
			c.Name = clean(c.Name)
			also := addressesOf(near, x.Net, c.MAC)
			if c.IP == "" && len(also) > 0 { // not from the router's own DHCP
				c.IP, c.Online = also[0], true
			}
			also = slices.DeleteFunc(also, func(ip string) bool { return ip == c.IP })
			like := Nearby{Net: x.Net, IP: c.IP}
			k := &known{name: c.Name, told: told{title: given}}
			if hw, err := net.ParseMAC(c.MAC); err == nil {
				copy(k.mac[:], hw)
			}
			describe(&like, k)
			if given == "" && c.Name == "" && c.MAC != s.MAC && r.behind(x.Net, c.IP, k.mac) {
				like = Nearby{Net: x.Net, IP: c.IP, Through: true}
			}
			d := RouterClient{MAC: c.MAC, IP: c.IP, Name: cmp.Or(given, c.Name), Given: given, Online: c.Online, Self: own[c.MAC] || c.MAC == s.MAC, Also: also,
				New: !seen, Near: like, Group: slices.Contains(s.Group.Devices, c.MAC), Blocked: c.Blocked}
			if until, ok := want[c.MAC]; ok {
				d.Paused = true
				if !until.IsZero() {
					d.Until = &until
				}
				d.Rule = slices.ContainsFunc(s.Rules, func(x RouterRule) bool { return slices.Contains(x.macs(l.clients), c.MAC) })
			}
			d.New = d.New && !d.Self
			x.Clients = append(x.Clients, d)
		}
		out = append(out, x)
	}
	return out
}
