package engine

import (
	"context"
	"sync"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/netsetup"
)

// The program looks whether what has to open in a network does. Tests change
// the times.
var (
	watchTick  = 2 * time.Second
	watchFirst = 5 * time.Second // after the network has come up
	watchAgain = 20 * time.Second
	watchBad   = time.Minute
	watchGood  = 5 * time.Minute
)

// WatchState is something that has to open, and whether it does.
type WatchState struct {
	config.Watch
	// State is wait before the first check, ok, bad, or off while its network
	// is off.
	State string `json:"state"`
	// Since tells when it stopped opening, and Step why.
	Since *time.Time `json:"since,omitempty"`
	Step  *Step      `json:"step,omitempty"`
}

type watchStatus struct {
	what   config.Watch
	state  string
	since  time.Time
	step   *Step
	failed int
	next   time.Time // zero while the network is off
	busy   bool
}

type watches struct {
	mu   sync.Mutex
	list map[string]*watchStatus
}

// watchThings runs the checks when they are due.
func (m *Manager) watchThings() {
	tick := time.NewTicker(watchTick)
	defer tick.Stop()
	last := time.Now()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-tick.C:
		}
		now := time.Now().Round(0) // the other clock may stand still during sleep
		woke := now.Sub(last) > 45*time.Second
		last = now
		m.watchDue(now, woke)
	}
}

func (m *Manager) watchDue(now time.Time, woke bool) {
	cfg := m.Config()
	m.watches.mu.Lock()
	defer m.watches.mu.Unlock()
	if len(cfg.Watches) == 0 {
		m.watches.list = nil
		return
	}
	list := map[string]*watchStatus{}
	for _, w := range cfg.Watches {
		s := m.watches.list[w.ID]
		if s == nil || s.what.Net != w.Net || s.what.Host != w.Host || s.what.Port != w.Port {
			s = &watchStatus{state: "wait"}
		}
		s.what = w
		list[w.ID] = s
		switch up := m.netUp(w.Net); {
		case !up:
			s.state, s.next, s.failed, s.step, s.since = "off", time.Time{}, 0, nil, time.Time{}
		case s.next.IsZero():
			s.state, s.next = "wait", now.Add(watchFirst)
		case woke:
			s.failed, s.next = 0, now.Add(watchFirst)
		case !s.busy && !now.Before(s.next):
			s.busy = true
			go m.watchCheck(s, w)
		}
	}
	m.watches.list = list
}

// netUp reports whether a network is on, and the computer has any way at all.
func (m *Manager) netUp(id string) bool {
	if sys, ok := systemSide(id, 0); ok {
		return sys.iface != "" && sys.ready()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.cfg.Profile(id)
	if p == nil {
		return false
	}
	s := m.profileStateLocked(*p)
	return s.State == "on" && !s.Offline
}

func (m *Manager) watchCheck(s *watchStatus, w config.Watch) {
	ctx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
	defer cancel()
	step := badStep(m.CheckDevice(ctx, w.Net, w.Host, w.Port), w.Port)
	cut := step != nil && len(netsetup.Defaults()) == 0
	now := time.Now().Round(0)
	m.watches.mu.Lock()
	defer m.watches.mu.Unlock()
	s.busy = false
	switch {
	case m.ctx.Err() != nil || s.next.IsZero(): // turned off meanwhile
	case step == nil:
		s.state, s.step, s.since, s.failed, s.next = "ok", nil, time.Time{}, 0, now.Add(watchGood)
	case step.Code == "noping":
		s.state, s.step, s.next = "wait", step, now.Add(watchGood) // nobody knows
	case cut && s.state != "bad":
		s.next = now.Add(watchAgain) // without a cable nothing opens, which is known
	default:
		if s.failed++; s.failed == 1 {
			s.since = now
		}
		s.step, s.next = step, now.Add(watchAgain)
		if s.failed > 1 {
			s.state, s.next = "bad", now.Add(watchBad)
		}
	}
}

// badStep is the one that keeps something from opening. A device without a
// port has to answer a ping, for which a report only warns.
func badStep(r Report, port uint16) *Step {
	for _, s := range r.Steps {
		if s.State == "fail" || port == 0 && s.Key == "path" && s.State == "warn" {
			return &s
		}
	}
	return nil
}

// WatchNow checks something at once, for the window.
func (m *Manager) WatchNow(id string) {
	m.watches.mu.Lock()
	defer m.watches.mu.Unlock()
	if s := m.watches.list[id]; s != nil && !s.next.IsZero() {
		s.next = time.Now().Round(0)
	}
}

func (m *Manager) watchStates() []WatchState {
	l := m.Config().Watches
	m.watches.mu.Lock()
	defer m.watches.mu.Unlock()
	out := []WatchState{}
	for _, w := range l {
		x := WatchState{Watch: w, State: "wait"}
		if s := m.watches.list[w.ID]; s != nil {
			x.State = s.state
			if s.step != nil && s.state != "ok" {
				step := *s.step
				x.Step = &step
			}
			if s.state == "bad" {
				since := s.since
				x.Since = &since
			}
		}
		out = append(out, x)
	}
	return out
}
