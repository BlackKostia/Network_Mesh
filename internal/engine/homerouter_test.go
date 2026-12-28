package engine

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"

	"network-mesh/internal/home"
	"network-mesh/internal/router"
)

const pcMAC = "02:00:00:00:00:77"

// sendRouter is a testRouter that can send devices through a computer.
type sendRouter struct {
	*testRouter
	has   *router.Through
	trial bool
	fail  error
}

func (r *sendRouter) Send(_ context.Context, t router.Through, _ time.Duration) error {
	if r.fail != nil {
		return r.fail
	}
	r.has, r.trial = &t, true
	return nil
}
func (r *sendRouter) Keep(context.Context) error {
	if !r.trial {
		return errors.New("gone back")
	}
	r.trial = false
	return nil
}
func (r *sendRouter) Sent(context.Context) (*router.Through, error) { return r.has, nil }
func (r *sendRouter) Back(context.Context) error                    { r.has, r.trial = nil, false; return nil }

type sendLab struct {
	*routerLab
	s     *sendRouter
	state home.State
}

func newSendLab(t *testing.T) *sendLab {
	l := &sendLab{routerLab: newRouterLab(t)}
	l.s = &sendRouter{testRouter: l.r}
	l.state = home.State{On: true, Status: home.Works, Numbers: &home.Numbers{Mask: "255.255.255.0", Gateway: "192.168.1.20", DNS: "9.9.9.9"}}
	l.hook()
	return l
}

func (l *sendLab) hook() {
	r := &l.m.routers
	r.open = func(context.Context, *router.Login) (router.Router, error) { l.r.opened++; return l.s, l.r.err }
	r.home = func() home.State { return l.state }
	r.ownMAC = func(netip.Addr) string { return pcMAC }
}

func (l *sendLab) tick() { l.m.tendSending(l.Context(), l.id) }

func (l *sendLab) sending() *Sending { return l.m.routers.states()[0].Sending }

func TestSendDevices(t *testing.T) {
	l := newSendLab(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	if c := code(l.m.SendDevices(ctx, l.id, false, nil)); c != "rt_nobody" {
		t.Error(c)
	}
	l.state.On = false
	if c := code(l.m.SendDevices(ctx, l.id, true, nil)); c != "home_off" {
		t.Error(c)
	}
	l.state.On = true
	must(l.m.SendDevices(ctx, l.id, false, []string{tab, kid, kid}))
	if h := l.s.has; h == nil || !l.s.trial || h.MAC != pcMAC || h.IP.String() != "192.168.1.20" || !slices.Equal(h.Devices, []string{kid, tab}) {
		t.Fatalf("%+v", h)
	}
	if s := l.sending(); s == nil || s.Trial == nil || !s.Set {
		t.Fatalf("%+v", s)
	}

	// Nobody answers, so the router goes back by itself.
	l.s.Back(ctx)
	l.now = l.now.Add(trialTime + 10*time.Second)
	if c := code(l.m.KeepSending(ctx, l.id)); c != "rt_too_late" || l.sending() != nil {
		t.Errorf("%s, %+v", c, l.sending())
	}

	// The router is restarted and forgets that it was only a trial.
	must(l.m.SendDevices(ctx, l.id, false, []string{kid}))
	l.s.trial = false
	l.now = l.now.Add(trialTime + 10*time.Second)
	if l.sending() != nil {
		t.Errorf("%+v", l.sending())
	}
	l.r.err = errors.New("no connection")
	l.tick()
	if l.m.routers.saved[0].Sending == nil {
		t.Error("forgotten while the router holds it")
	}
	l.r.err = nil
	l.now = l.now.Add(time.Minute)
	if l.tick(); l.s.has != nil || l.m.routers.saved[0].Sending != nil {
		t.Errorf("%+v", l.s.has)
	}
	must(l.m.SendDevices(ctx, l.id, false, []string{kid}))
	l.s.trial = false
	must(l.m.KeepSending(ctx, l.id)) // the user did answer in time

	must(l.m.SendDevices(ctx, l.id, false, []string{kid, tab}))
	must(l.m.KeepSending(ctx, l.id))
	if s := l.sending(); l.s.trial || s.Trial != nil {
		t.Errorf("%+v", s)
	}
	n := l.r.opened
	l.tick()
	if l.r.opened != n {
		t.Error("signed in without a reason")
	}

	// The computer gets a new address.
	l.state.Numbers.Gateway = "192.168.1.21"
	l.tick()
	if l.s.has.IP.String() != "192.168.1.21" || l.s.trial {
		t.Errorf("%+v", l.s.has)
	}

	// The router can pause only what goes through itself.
	must(l.m.PauseDevices(ctx, l.id, []string{kid}, time.Time{}))
	l.tick()
	if !slices.Equal(l.s.has.Devices, []string{tab}) {
		t.Errorf("%+v", l.s.has)
	}
	must(l.m.SendDevices(ctx, l.id, true, nil)) // needs no trial any more
	if h := l.s.has; len(h.Devices) != 0 || !slices.Equal(h.Except, []string{kid}) || l.s.trial {
		t.Errorf("%+v", h)
	}
	must(l.m.ResumeDevices(ctx, l.id, []string{kid}))
	l.tick()
	if len(l.s.has.Except) != 0 {
		t.Errorf("%+v", l.s.has)
	}

	// The computer is shut down and starts again.
	l.m.releaseDevices(ctx)
	if l.s.has != nil || l.sending() == nil || l.sending().Set {
		t.Errorf("%+v, %+v", l.s.has, l.sending())
	}
	l.m = &Manager{dir: l.m.dir, ctx: ctx}
	l.start()
	l.hook()
	l.state.Numbers = nil // not at home yet
	l.tick()
	if l.s.has != nil {
		t.Error("sent to a computer that is not there")
	}
	l.state.Numbers = &home.Numbers{Mask: "255.255.255.0", Gateway: "192.168.1.20", DNS: "9.9.9.9"}
	l.tick()
	if l.s.has == nil || !l.sending().Set {
		t.Error("not sent again after the start")
	}

	// The computer sleeps for a while.
	l.m.fallAsleep(time.Second)
	l.tick()
	if l.s.has != nil || l.sending() == nil {
		t.Errorf("asleep: %+v, %+v", l.s.has, l.sending())
	}
	l.m.wakeUp()
	l.tick()
	if l.s.has == nil {
		t.Error("not sent again after the sleep")
	}

	// A router in another network gets nothing.
	l.state.Numbers = &home.Numbers{Mask: "255.255.255.0", Gateway: "192.168.8.20", DNS: "9.9.9.9"}
	l.tick()
	if l.s.has.IP.String() != "192.168.1.20" {
		t.Errorf("%+v", l.s.has)
	}

	// The VPN is no longer shared.
	l.state = home.State{}
	l.tick()
	if l.s.has != nil || l.sending() != nil {
		t.Errorf("%+v, %+v", l.s.has, l.sending())
	}
}

func TestSendDevicesFails(t *testing.T) {
	l := newSendLab(t)
	l.s.fail = router.ErrIgnored
	if c := code(l.m.SendDevices(t.Context(), l.id, true, nil)); c != "rt_ignored" || l.sending() != nil {
		t.Errorf("%s, %+v", c, l.sending())
	}
	l.s.fail = nil
	if err := l.m.SendDevices(t.Context(), l.id, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := l.m.RemoveRouter(t.Context(), l.id, false); err != nil || l.s.has != nil {
		t.Errorf("%v, %+v", err, l.s.has)
	}
	l = newSendLab(t)
	l.m.routers.open = func(context.Context, *router.Login) (router.Router, error) { return l.r, nil }
	if c := code(l.m.SendDevices(t.Context(), l.id, true, nil)); c != "rt_through" {
		t.Error(c)
	}
}
