package engine

import (
	"slices"
	"testing"
	"time"

	"network-mesh/internal/router"
)

func TestRouterRules(t *testing.T) {
	const later = "02:77:77:77:77:77"
	l := newRouterLab(t)
	set := func(rules ...RouterRule) error { return l.m.SetRouterRules(t.Context(), l.id, rules) }
	states := func() (out []string) {
		for _, x := range l.m.routers.states()[0].Rules {
			out = append(out, x.State)
		}
		return
	}
	for _, bad := range []string{"", "tv", "8.8.8.8", "fe80::1", "01:00:5e:00:00:01", "ff:ff:ff:ff:ff:ff"} {
		if err := set(RouterRule{Device: bad, On: true}); code(err) != "rt_rule" {
			t.Errorf("%q: %v", bad, err)
		}
	}
	for _, own := range []string{"192.168.1.1", "02-00-00-00-00-01"} {
		if err := set(RouterRule{Device: own, On: true}); code(err) != "rt_own" {
			t.Errorf("%q: %v", own, err)
		}
	}
	// One by the hardware address, one by the IP address, one that is not there yet.
	if err := set(RouterRule{Device: "02-11-22-33-44-55", On: true}, RouterRule{Device: "192.168.1.6", On: true}, RouterRule{Device: "192.168.1.9", On: true}, RouterRule{Device: later}); err != nil {
		t.Fatal(err)
	}
	l.at(21, 12, 1, kid, tab)
	if got := states(); !slices.Equal(got, []string{"on", "on", "wait", "off"}) {
		t.Fatal(got)
	}
	if c := l.m.routers.states()[0].Clients[0]; !c.Rule || !c.Paused || c.Until != nil {
		t.Fatalf("%+v", c)
	}
	// A device that is away stays blocked, and the rule survives a restart.
	all := l.r.clients
	l.r.clients = all[:1]
	l.at(21, 12, 10, kid)
	if _, still := l.m.routers.saved[0].Applied[tab]; !still {
		t.Error("the rule let go of a device that is away")
	}
	// Another rule does not let go of it either.
	if err := set(append(slices.Clone(l.m.routers.states()[0].Rules), RouterRule{Device: "192.168.1.77", On: true})...); err != nil {
		t.Fatal(err)
	}
	l.at(21, 12, 11, kid)
	if _, still := l.m.routers.saved[0].Applied[tab]; !still {
		t.Error("a new rule let go of a device that is away")
	}
	l.m = &Manager{dir: l.m.dir, ctx: t.Context()}
	l.start()
	// Somebody else has the address now, and the third one has come.
	l.r.clients = append(slices.Clone(all[:1]), router.Client{MAC: tab, IP: "192.168.1.9", Online: true, Blocked: true}, router.Client{MAC: later, IP: "192.168.1.6", Online: true})
	l.at(21, 12, 20, kid, tab, later)
	// "Turn on" in the list ends the rule too.
	if err := l.m.ResumeDevices(t.Context(), l.id, []string{kid}); err != nil {
		t.Fatal(err)
	}
	l.at(21, 12, 21, tab, later)
	if err := set(); err != nil {
		t.Fatal(err)
	}
	l.at(21, 12, 22)
}

// A router that blocks only devices it knows must not hold up the others.
func TestRouterRuleWaits(t *testing.T) {
	const later = "02:77:77:77:77:77"
	l := newRouterLab(t)
	l.r.unknown = true
	if err := l.m.SetRouterRules(t.Context(), l.id, []RouterRule{{Device: later, On: true}, {Device: kid, On: true}}); err != nil {
		t.Fatal(err)
	}
	n := l.r.opened
	l.at(21, 12, 1, kid)
	if l.r.opened != n {
		t.Error("signed in without a reason")
	}
	l.r.clients = append(l.r.clients, router.Client{MAC: later, IP: "192.168.1.9", Online: true})
	l.at(21, 12, 6, kid, later)
	// After an hour it looks less often.
	if err := l.m.SetRouterRules(t.Context(), l.id, append(slices.Clone(l.m.routers.states()[0].Rules), RouterRule{Device: "02:88:88:88:88:88", On: true})); err != nil {
		t.Fatal(err)
	}
	l.at(21, 12, 12, kid, later)
	n = l.r.opened
	l.at(21, 13, 20, kid, later)
	l.at(21, 13, 30, kid, later)
	if l.r.opened != n+1 {
		t.Errorf("%d looks", l.r.opened-n)
	}
	l.at(21, 14, 21, kid, later)
	if l.r.opened != n+2 {
		t.Errorf("%d looks", l.r.opened-n)
	}
	// If the router refuses, the old rules stay.
	l.r.refuse = router.ErrRules
	if err := l.m.SetRouterRules(t.Context(), l.id, []RouterRule{{Device: tab, On: true}}); code(err) != "rt_rules" {
		t.Error(err)
	}
	if got := l.m.routers.states()[0].Rules; len(got) != 3 {
		t.Errorf("%+v", got)
	}
}

// If a router that keeps a journal cannot be reached, it stays with everything
// that was wanted of it.
func TestRemoveRouterKeepsRules(t *testing.T) {
	l := newVisitsLab(t)
	before := "before"
	s := l.m.routers.saved[0]
	s.Journal, s.Group.On = &before, true
	if err := l.m.SetRouterRules(t.Context(), l.id, []RouterRule{{Device: kid, On: true}}); err != nil {
		t.Fatal(err)
	}
	if err := l.m.PauseDevices(t.Context(), l.id, []string{tab}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	l.j.stuck = router.ErrRules
	if err := l.m.RemoveRouter(t.Context(), l.id, false); code(err) != "rt_left" {
		t.Fatal(err)
	}
	l.m.tend(t.Context(), l.id, true, true)
	if got := l.r.blocked(); !slices.Equal(got, []string{kid, tab}) || !s.Group.On {
		t.Errorf("blocked %v, timetable %v", got, s.Group.On)
	}
}
