package engine

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"network-mesh/internal/router"
)

const wgFile = "[Interface]\nPrivateKey = AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\nAddress = 10.2.0.2/32\n[Peer]\nPublicKey = AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\nAllowedIPs = 0.0.0.0/0\nEndpoint = 192.0.2.1:51820\n"

// vpnRouter is a testRouter that can hold a VPN.
type vpnRouter struct {
	*testRouter
	has   *router.VPNState
	trial bool
	fail  error
}

func (r *vpnRouter) Connect(_ context.Context, _ *router.WireGuard, m router.Members, _ time.Duration) error {
	r.has, r.trial = &router.VPNState{Devices: m}, true
	return r.fail
}
func (r *vpnRouter) Members(_ context.Context, m router.Members) error { r.has.Devices = m; return nil }
func (r *vpnRouter) KeepVPN(context.Context) error {
	if !r.trial {
		return errors.New("gone back")
	}
	r.trial = false
	return nil
}
func (r *vpnRouter) VPN(context.Context) (*router.VPNState, error) { return r.has, nil }
func (r *vpnRouter) Disconnect(context.Context) error              { r.has, r.trial = nil, false; return nil }

func TestRouterVPN(t *testing.T) {
	l := newRouterLab(t)
	v := &vpnRouter{testRouter: l.r}
	l.m.routers.open = func(context.Context, *router.Login) (router.Router, error) { return v, l.r.err }
	ctx := t.Context()
	state := func() *RouterVPN { return l.m.routers.states()[0].VPN }
	set := func(file string, all bool, devices ...string) string {
		return code(l.m.SetRouterVPN(ctx, RouterVPNInput{ID: l.id, Name: "Trips", File: file, All: all, Devices: devices}))
	}
	for want, got := range map[string]string{"rt_nobody": set(wgFile, false), "rt_vpn_file": set("x", true)} {
		if want != got {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if c := set("", true); c != "rt_vpn_file" || state() != nil {
		t.Error(c)
	}

	// It fails, and nothing stays.
	v.fail = &router.Error{Code: "rt_vpn_install"}
	if c := set(wgFile, true); c != "rt_vpn_install" || v.has != nil || state() != nil {
		t.Errorf("%q, %+v, %+v", c, v.has, state())
	}
	v.fail = nil

	if c := set(wgFile, false, tab, kid); c != "" || !slices.Equal(v.has.Devices, []string{kid, tab}) {
		t.Fatalf("%q, %+v", c, v.has)
	}
	if s := state(); s == nil || s.Trial == nil || s.Works || !s.Known || s.Name != "Trips" {
		t.Fatalf("%+v", s)
	}
	v.has.Seen = l.now
	l.now = l.now.Add(30 * time.Second)
	if err := l.m.LookRouterVPN(ctx, l.id); err != nil || !state().Works {
		t.Errorf("%v, %+v", err, state())
	}

	// Nobody answers.
	v.Disconnect(ctx)
	l.now = l.now.Add(trialTime)
	if err := l.m.LookRouterVPN(ctx, l.id); err != nil || state() != nil {
		t.Errorf("%v, %+v", err, state())
	}
	if c := code(l.m.KeepRouterVPN(ctx, l.id)); c != "rt_too_late" {
		t.Error(c)
	}

	// The router is restarted and forgets that it was only a trial.
	set(wgFile, false, kid)
	v.trial = false
	l.m.tendVPN(ctx, l.id)
	if v.has == nil || state() == nil {
		t.Error("the trial ended too soon")
	}
	l.now = l.now.Add(trialTime + 10*time.Second)
	l.r.err = errors.New("no connection")
	l.m.tendVPN(ctx, l.id)
	if l.m.routers.saved[0].VPN == nil || state() != nil {
		t.Error("forgotten while its keys are in the router")
	}
	l.r.err = nil
	l.m.tendVPN(ctx, l.id) // not again at once
	if v.has == nil {
		t.Error("no pause between two tries")
	}
	l.now = l.now.Add(time.Minute)
	if l.m.tendVPN(ctx, l.id); v.has != nil || l.m.routers.saved[0].VPN != nil {
		t.Errorf("%+v", v.has)
	}

	set(wgFile, false, kid)
	if err := l.m.KeepRouterVPN(ctx, l.id); err != nil || state().Trial != nil {
		t.Errorf("%v, %+v", err, state())
	}
	if c := set("", true); c != "" || len(v.has.Devices) != 0 || !state().All || state().Name != "Trips" {
		t.Errorf("%q, %+v, %+v", c, v.has, state())
	}
	if err := l.m.RemoveRouter(ctx, l.id, false); err != nil || v.has != nil {
		t.Errorf("%v, %+v", err, v.has)
	}
}
