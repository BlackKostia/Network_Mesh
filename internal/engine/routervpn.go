package engine

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/router"
)

// routerVPN is a VPN that a router itself is connected to, for devices at home.
// Its keys are only in the router.
type routerVPN struct {
	Name    string    `json:"name"`
	All     bool      `json:"all"`
	Devices []string  `json:"devices"`
	Trial   time.Time `json:"trial,omitzero"` // when the router goes back by itself

	fails int
	next  time.Time
}

// RouterVPN is that for the window.
type RouterVPN struct {
	Name    string     `json:"name"`
	All     bool       `json:"all"`
	Devices []string   `json:"devices"`
	Trial   *time.Time `json:"trial,omitempty"`
	// Works says that the VPN server answered lately, as far as Known.
	Works bool `json:"works"`
	Known bool `json:"known"`
}

// The server and the router greet each other every two minutes.
const vpnAnswers = 3*time.Minute + 30*time.Second

func (s *savedRouter) vpn(l *liveRouter, now time.Time) *RouterVPN {
	x := s.VPN
	if x == nil || trialOver(x.Trial, now) {
		return nil
	}
	out := &RouterVPN{Name: x.Name, All: x.All, Devices: append([]string{}, x.Devices...), Known: l.vpn != nil}
	out.Works = out.Known && l.vpnAt.Sub(l.vpn.Seen) < vpnAnswers
	if !x.Trial.IsZero() {
		t := x.Trial
		out.Trial = &t
	}
	return out
}

// RouterVPNInput is a choice of the user. Without File, only the devices change.
type RouterVPNInput struct {
	ID      string
	Name    string
	File    string // the text of a file of WireGuard
	All     bool
	Devices []string
}

// SetRouterVPN has the router connect to a VPN, on trial at first.
func (m *Manager) SetRouterVPN(ctx context.Context, in RouterVPNInput) error {
	list := router.Members{}
	for _, d := range in.Devices {
		if d = router.MAC(d); d == "" {
			return &config.Error{Code: "rt_own"}
		}
		list = append(list, d)
	}
	slices.Sort(list)
	if list = slices.Compact(list); in.All {
		list = router.Members{}
	} else if len(list) == 0 {
		return &config.Error{Code: "rt_nobody"}
	}
	var w *router.WireGuard
	if in.File != "" {
		var err error
		if w, err = router.ParseWireGuard(in.File); err != nil {
			return routerError(err)
		}
	}
	return m.withTunnel(ctx, in.ID, 2*time.Minute, func(ctx context.Context, s *savedRouter, l *liveRouter, c router.Tunnel) error {
		r := &m.routers
		r.mu.Lock()
		old, now := s.VPN, r.now()
		if s.Sending != nil {
			r.mu.Unlock()
			return &config.Error{Code: "rt_both"}
		}
		r.mu.Unlock()
		if w == nil {
			if old == nil {
				return &config.Error{Code: "rt_vpn_file"}
			}
			if err := c.Members(ctx, list); err != nil {
				return routerError(err)
			}
			x := *old
			x.All, x.Devices = in.All, list
			return m.keepVPN(s, &x)
		}
		// Saved before the router knows it, so that it is taken back whatever
		// happens. Installing WireGuard in the router can take a minute.
		x := &routerVPN{Name: cmp.Or(strings.TrimSpace(in.Name), "WireGuard"), All: in.All, Devices: list, Trial: now.Add(3 * trialTime)}
		if err := m.keepVPN(s, x); err != nil {
			return err
		}
		if err := c.Connect(ctx, w, list, trialTime); err != nil {
			if undo, cancel := context.WithTimeout(m.ctx, routerTime); c.Disconnect(undo) == nil {
				cancel()
				return errors.Join(routerError(err), m.keepVPN(s, nil))
			} else {
				cancel()
			}
			return routerError(err)
		}
		y := *x
		r.mu.Lock()
		y.Trial = r.now().Add(trialTime)
		r.mu.Unlock()
		m.lookVPN(ctx, l, c)
		return m.keepVPN(s, &y)
	})
}

func (m *Manager) keepVPN(s *savedRouter, x *routerVPN) error {
	m.routers.mu.Lock()
	defer m.routers.mu.Unlock()
	s.VPN = x
	return m.saveRoutersLocked()
}

// lookVPN asks the router whether its VPN works. It reports whether there is
// one.
func (m *Manager) lookVPN(ctx context.Context, l *liveRouter, c router.Tunnel) bool {
	v, err := c.VPN(ctx)
	r := &m.routers
	r.mu.Lock()
	defer r.mu.Unlock()
	if err == nil {
		l.vpn, l.vpnAt = v, r.now()
	}
	return err != nil || v != nil
}

// KeepRouterVPN ends the trial.
func (m *Manager) KeepRouterVPN(ctx context.Context, id string) error {
	return m.withTunnel(ctx, id, routerTime, func(ctx context.Context, s *savedRouter, l *liveRouter, c router.Tunnel) error {
		m.routers.mu.Lock()
		x := s.VPN
		m.routers.mu.Unlock()
		if x == nil {
			return &config.Error{Code: "rt_too_late"}
		}
		if c.KeepVPN(ctx) != nil {
			// It has gone back, or was restarted, and then the VPN stays.
			switch now, err := c.VPN(ctx); {
			case err != nil:
				return routerError(err)
			case now == nil:
				return errors.Join(&config.Error{Code: "rt_too_late"}, m.keepVPN(s, nil))
			}
		}
		y := *x
		y.Trial = time.Time{}
		return m.keepVPN(s, &y)
	})
}

// tendVPN makes sure that nothing is left of a trial that nobody has kept. A
// router that was restarted meanwhile does not go back by itself, and there are
// keys in it.
func (m *Manager) tendVPN(ctx context.Context, id string) {
	r := &m.routers
	r.mu.Lock()
	s, l, err := r.getLocked(id)
	idle := err != nil || s.VPN == nil || !trialOver(s.VPN.Trial, r.now()) || r.now().Before(s.VPN.next)
	r.mu.Unlock()
	if idle || !l.busy.TryLock() {
		return
	}
	l.busy.Unlock()
	var x *routerVPN
	err = m.withTunnel(ctx, id, routerTime, func(ctx context.Context, s *savedRouter, l *liveRouter, c router.Tunnel) error {
		r.mu.Lock()
		x = s.VPN
		done := x == nil || !trialOver(x.Trial, r.now())
		r.mu.Unlock()
		if done {
			return nil
		}
		if v, err := c.VPN(ctx); err != nil || v != nil {
			if err := c.Disconnect(ctx); err != nil {
				return err
			}
		}
		return m.keepVPN(s, nil)
	})
	if err != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		if x == nil { // it did not even let us in
			x = s.VPN
		}
		if x != nil {
			x.fails++
			x.next = r.now().Add(min(15*time.Second<<min(x.fails-1, 5), 5*time.Minute))
		}
	}
}

// EndRouterVPN takes the VPN out of the router.
func (m *Manager) EndRouterVPN(ctx context.Context, id string) error {
	return m.withTunnel(ctx, id, routerTime, func(ctx context.Context, s *savedRouter, l *liveRouter, c router.Tunnel) error {
		if err := c.Disconnect(ctx); err != nil {
			return routerError(err)
		}
		return m.keepVPN(s, nil)
	})
}

// LookRouterVPN asks the router whether its VPN works, for an open window.
func (m *Manager) LookRouterVPN(ctx context.Context, id string) error {
	r := &m.routers
	r.mu.Lock()
	s, l, err := r.getLocked(id)
	idle := err != nil || s.VPN == nil || trialOver(s.VPN.Trial, r.now()) || l.vpn != nil && r.now().Sub(l.vpnAt) < 20*time.Second || l.stopped
	r.mu.Unlock()
	if idle || !l.busy.TryLock() { // the window asks again
		return err
	}
	l.busy.Unlock()
	return m.withTunnel(ctx, id, routerTime, func(ctx context.Context, s *savedRouter, l *liveRouter, c router.Tunnel) error {
		if m.lookVPN(ctx, l, c) {
			return nil
		}
		return m.keepVPN(s, nil) // the trial has ended, or somebody has removed it
	})
}

func (m *Manager) withTunnel(ctx context.Context, id string, within time.Duration, do func(context.Context, *savedRouter, *liveRouter, router.Tunnel) error) error {
	r := &m.routers
	r.mu.Lock()
	s, l, err := r.getLocked(id)
	r.mu.Unlock()
	if err != nil {
		return err
	}
	l.busy.Lock()
	defer l.busy.Unlock()
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	c, err := m.signIn(ctx, s)
	if err != nil {
		return routerError(err)
	}
	defer c.Close()
	t, ok := c.(router.Tunnel)
	if !ok {
		return &config.Error{Code: "rt_vpn_none"}
	}
	return do(ctx, s, l, t)
}
