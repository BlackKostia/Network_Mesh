package engine

import (
	"context"
	"errors"
	"log"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/home"
	"network-mesh/internal/router"
)

// trialTime is how long a router waits for the user's "keep" before it goes
// back to how it was.
const trialTime = 3 * time.Minute

// sending is the choice that a router sends devices through this computer, for
// the VPN that is shared with them.
type sending struct {
	All     bool     `json:"all"`
	Devices []string `json:"devices"`
	// Trial is when the router goes back by itself, zero once the user has kept
	// the choice.
	Trial time.Time `json:"trial,omitzero"`
	// Last is what the router holds now, nil if this program has taken it back,
	// for example when the computer was shut down.
	Last *router.Through `json:"last,omitempty"`

	fails int
	next  time.Time
}

// Sending is that choice for the window.
type Sending struct {
	All     bool       `json:"all"`
	Devices []string   `json:"devices"`
	Trial   *time.Time `json:"trial,omitempty"`
	Set     bool       `json:"set"` // the router does it now
}

// trialOver reports whether a router has gone back by itself, as far as this
// computer can tell. One that was restarted in that time has not: tendSending
// and tendVPN ask it.
func trialOver(end, now time.Time) bool { return !end.IsZero() && now.After(end.Add(5*time.Second)) }

func (s *savedRouter) sending(now time.Time) *Sending {
	x := s.Sending
	if x == nil || trialOver(x.Trial, now) {
		return nil
	}
	out := &Sending{All: x.All, Devices: append([]string{}, x.Devices...), Set: x.Last != nil}
	if !x.Trial.IsZero() {
		t := x.Trial
		out.Trial = &t
	}
	return out
}

// macWith is the hardware address of the computer's adapter that has ip.
func macWith(ip netip.Addr) string {
	list, _ := net.Interfaces()
	for _, i := range list {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Unmap() == ip {
				return router.MAC(i.HardwareAddr.String())
			}
		}
	}
	return ""
}

// throughLocked is what the router should hold for the choice. It is nil while
// this computer cannot take the devices.
func (r *routers) throughLocked(s *savedRouter, x *sending) *router.Through {
	st := r.home()
	if !st.On || st.Numbers == nil {
		return nil
	}
	ip, err := netip.ParseAddr(st.Numbers.Gateway)
	dns, err2 := netip.ParseAddr(st.Numbers.DNS)
	mac := r.ownMAC(ip)
	if gate, ok := hostIP(s.Login.Host); err != nil || err2 != nil || mac == "" || !ok || !sameNet(st.Numbers, ip, gate) {
		return nil
	}
	t := &router.Through{MAC: mac, IP: ip, DNS: dns}
	// The router cannot pause the internet of a device that goes through the
	// computer, so a paused one keeps to the router.
	_, l, _ := r.getLocked(s.ID)
	paused := s.want(l.clients, map[string]bool{mac: true}, r.now())
	if x.All {
		for m := range paused {
			t.Except = append(t.Except, m)
		}
		slices.Sort(t.Except)
		return t
	}
	for _, m := range x.Devices {
		if _, off := paused[m]; !off && m != mac {
			t.Devices = append(t.Devices, m)
		}
	}
	return t
}

func sameNet(n *home.Numbers, a, b netip.Addr) bool {
	mask, err := netip.ParseAddr(n.Mask)
	if err != nil || !mask.Is4() {
		return false
	}
	m := mask.As4()
	ones, _ := net.IPMask(m[:]).Size()
	p, err := a.Prefix(ones)
	return err == nil && p.Contains(b)
}

func sameThrough(a, b *router.Through) bool {
	return a != nil && b != nil && a.MAC == b.MAC && a.IP == b.IP && a.DNS == b.DNS && slices.Equal(a.Devices, b.Devices) && slices.Equal(a.Except, b.Except)
}

// gateway signs in to a router that can send devices elsewhere.
func (m *Manager) gateway(ctx context.Context, s *savedRouter) (router.Gateway, error) {
	c, err := m.signIn(ctx, s)
	if err != nil {
		return nil, routerError(err)
	}
	g, ok := c.(router.Gateway)
	if !ok {
		c.Close()
		return nil, &config.Error{Code: "rt_through"}
	}
	return g, nil
}

// SendDevices has the router send devices through this computer, on trial at
// first. The VPN must be shared already.
func (m *Manager) SendDevices(ctx context.Context, id string, all bool, devices []string) error {
	r := &m.routers
	list := []string{}
	own := ownMACs()
	r.mu.Lock()
	s, l, err := r.getLocked(id)
	r.mu.Unlock()
	if err != nil {
		return err
	}
	for _, d := range devices {
		if d = router.MAC(d); d == "" || own[d] || d == s.MAC {
			return &config.Error{Code: "rt_own"}
		}
		list = append(list, d)
	}
	slices.Sort(list)
	if list = slices.Compact(list); !all && len(list) == 0 {
		return &config.Error{Code: "rt_nobody"}
	}
	l.busy.Lock()
	defer l.busy.Unlock()
	ctx, cancel := context.WithTimeout(ctx, routerTime)
	defer cancel()
	r.mu.Lock()
	if s.VPN != nil {
		r.mu.Unlock()
		return &config.Error{Code: "rt_both"}
	}
	old := s.Sending
	x := &sending{All: all, Devices: list}
	if all {
		x.Devices = []string{}
	}
	t := r.throughLocked(s, x)
	r.mu.Unlock()
	if t == nil {
		return &config.Error{Code: "home_off"}
	}
	if !all && len(t.Devices) == 0 {
		return &config.Error{Code: "rt_all_paused"}
	}
	c, err := m.gateway(ctx, s)
	if err != nil {
		return err
	}
	defer c.Close()
	// Another list of devices for a router that already does it needs no trial.
	kept := old != nil && old.Trial.IsZero() && old.Last != nil
	r.mu.Lock()
	if !kept {
		x.Trial = r.now().Add(trialTime)
	}
	x.Last = t
	s.Sending = x // before the router knows it, so that it is taken back whatever happens
	err = m.saveRoutersLocked()
	r.mu.Unlock()
	if err == nil {
		err = c.Send(ctx, *t, trialTime)
	}
	if err == nil && kept {
		err = c.Keep(ctx)
	}
	if err == nil {
		return nil
	}
	undone := c.Back(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	if undone == nil {
		s.Sending = nil
	} else if kept {
		x.Last = &router.Through{} // nobody knows, so tendSending sets it again
	}
	return errors.Join(routerError(err), m.saveRoutersLocked())
}

// KeepSending ends the trial.
func (m *Manager) KeepSending(ctx context.Context, id string) error {
	return m.changeSending(ctx, id, func(ctx context.Context, c router.Gateway, x *sending) (*sending, error) {
		if c.Keep(ctx) != nil {
			// It has gone back, or was restarted, and then the choice stays.
			switch now, err := c.Sent(ctx); {
			case err != nil:
				return nil, routerError(err)
			case now == nil:
				return nil, &config.Error{Code: "rt_too_late"}
			case !sameThrough(now, x.Last): // tendSending will take it back
				return nil, &config.Error{Code: "rt_through"}
			}
		}
		y := *x
		y.Trial = time.Time{}
		return &y, nil
	})
}

// EndSending makes the router work as before.
func (m *Manager) EndSending(ctx context.Context, id string) error {
	return m.changeSending(ctx, id, func(ctx context.Context, c router.Gateway, _ *sending) (*sending, error) {
		return nil, routerError(c.Back(ctx))
	})
}

func (m *Manager) changeSending(ctx context.Context, id string, do func(context.Context, router.Gateway, *sending) (*sending, error)) error {
	r := &m.routers
	r.mu.Lock()
	s, l, err := r.getLocked(id)
	r.mu.Unlock()
	if err != nil {
		return err
	}
	l.busy.Lock()
	defer l.busy.Unlock()
	r.mu.Lock()
	x := s.Sending
	r.mu.Unlock()
	if x == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, routerTime)
	defer cancel()
	c, err := m.gateway(ctx, s)
	if err != nil {
		return err
	}
	defer c.Close()
	y, err := do(ctx, c, x)
	if err != nil && y == nil {
		var e *config.Error
		if !errors.As(err, &e) || e.Code != "rt_too_late" {
			return err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s.Sending = y
	return errors.Join(err, m.saveRoutersLocked())
}

// tendSending keeps the router as the user wants it: it takes the devices back
// when the VPN is no longer shared, and tells them the new address when the
// computer has got one.
func (m *Manager) tendSending(ctx context.Context, id string) {
	r := &m.routers
	r.mu.Lock()
	s, l, err := r.getLocked(id)
	if err != nil || s.Sending == nil || r.asleep || r.now().Before(s.Sending.next) {
		r.mu.Unlock()
		return
	}
	x := s.Sending
	over := trialOver(x.Trial, r.now())
	if !x.Trial.IsZero() && !over {
		r.mu.Unlock()
		return
	}
	off := !r.home().On
	want := r.throughLocked(s, x)
	r.mu.Unlock()
	if !over && !off && (want == nil || sameThrough(want, x.Last)) || !l.busy.TryLock() {
		return
	}
	defer l.busy.Unlock()
	r.mu.Lock()
	idle := r.asleep || s.Sending != x
	r.mu.Unlock()
	if idle {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, routerTime)
	defer cancel()
	c, err := m.gateway(ctx, s)
	if err == nil {
		defer c.Close()
		switch {
		case over:
			var left *router.Through
			if left, err = c.Sent(ctx); err != nil || left != nil {
				err = c.Back(ctx)
			}
		case off || !x.All && len(want.Devices) == 0: // all of them are paused
			err = c.Back(ctx)
		default:
			if err = c.Send(ctx, *want, trialTime); err == nil {
				err = c.Keep(ctx)
			}
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if s.Sending != x {
		return
	}
	if err != nil {
		if x.fails++; x.fails == 1 {
			log.Printf("router: devices through this computer: %v", err)
		}
		x.next = r.now().Add(min(15*time.Second<<min(x.fails-1, 5), 5*time.Minute))
		return
	}
	x.fails, x.next = 0, time.Time{}
	if x.Last = want; off || over {
		s.Sending = nil
	}
	m.saveRoutersLocked()
}

func (m *Manager) sendsDevices() bool {
	m.routers.mu.Lock()
	defer m.routers.mu.Unlock()
	return slices.ContainsFunc(m.routers.saved, func(s *savedRouter) bool { return s.Sending != nil && s.Sending.Last != nil })
}

// fallAsleep gives the devices back before the computer sleeps, and wakeUp
// lets tendSending take them again.
func (m *Manager) fallAsleep(within time.Duration) {
	m.setAsleep(true)
	if m.sendsDevices() {
		ctx, cancel := context.WithTimeout(m.ctx, within)
		defer cancel()
		m.releaseDevices(ctx)
	}
}

func (m *Manager) wakeUp() { m.setAsleep(false) }

func (m *Manager) setAsleep(on bool) {
	r := &m.routers
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asleep = on
	for _, s := range r.saved {
		if s.Sending != nil {
			s.Sending.next = time.Time{}
		}
	}
}

// releaseDevices gives the devices back to the routers before nobody here can
// take them. The choice stays, for the next start.
func (m *Manager) releaseDevices(ctx context.Context) {
	r := &m.routers
	r.mu.Lock()
	var list []*savedRouter
	var locks []*sync.Mutex
	for _, s := range r.saved {
		if s.Sending != nil && s.Sending.Last != nil {
			_, l, _ := r.getLocked(s.ID)
			list, locks = append(list, s), append(locks, &l.busy)
		}
	}
	r.mu.Unlock()
	for i, s := range list {
		for !locks[i].TryLock() { // whoever has it is being cancelled
			if time.Sleep(50 * time.Millisecond); ctx.Err() != nil {
				return
			}
		}
		defer locks[i].Unlock()
		c, err := m.gateway(ctx, s)
		if err == nil {
			err = c.Back(ctx)
			c.Close()
		}
		if err != nil {
			log.Printf("router: devices still go through this computer: %v", err)
			continue
		}
		r.mu.Lock()
		if s.Sending != nil {
			if s.Sending.Last = nil; !s.Sending.Trial.IsZero() {
				s.Sending = nil
			}
			m.saveRoutersLocked()
		}
		r.mu.Unlock()
	}
}
