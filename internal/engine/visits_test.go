package engine

import (
	"cmp"
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"network-mesh/internal/home"
	"network-mesh/internal/router"
)

// journalRouter also keeps the names of sites.
type journalRouter struct {
	*testRouter
	on    bool
	ended []string
	list  []router.Visit
	fail  error
	// The answer to the start gets lost, and the end fails.
	lost, stuck error
}

func (r *journalRouter) JournalState(context.Context) (string, bool, error) {
	return "before", false, r.fail
}
func (r *journalRouter) StartJournal(context.Context) error {
	r.on = true
	return r.lost
}
func (r *journalRouter) EndJournal(_ context.Context, undo string) error {
	if r.fail != nil || r.stuck != nil {
		return cmp.Or(r.fail, r.stuck)
	}
	r.on, r.ended = false, append(r.ended, undo)
	return nil
}
func (r *journalRouter) Visits(context.Context, []string) ([]router.Visit, error) {
	return r.list, r.fail
}

type visitsLab struct {
	*routerLab
	j    *journalRouter
	here bool // whether there is a network for the page
}

func newVisitsLab(t *testing.T) *visitsLab {
	l := &visitsLab{routerLab: newRouterLab(t), here: true}
	l.now = time.Now()
	l.j = &journalRouter{testRouter: l.r}
	l.m.routers.open = func(context.Context, *router.Login) (router.Router, error) { return l.j, l.r.err }
	l.m.routers.home = func() home.State { return home.State{} }
	l.m.routers.saved[0].Login.Kind = "openwrt"
	l.load()
	t.Cleanup(l.m.visits.close)
	return l
}

func (l *visitsLab) load() {
	if err := l.m.loadVisits(); err != nil {
		l.Fatal(err)
	}
	l.m.visits.addr = func() (netip.Prefix, bool) { return netip.MustParsePrefix("127.0.0.1/8"), l.here }
}

func (l *visitsLab) sites(mac string) (out []string) {
	for _, r := range l.m.Visits(mac, time.Now().Format("2006-01-02")).Rows {
		out = append(out, r.Site)
	}
	slices.Sort(out)
	return out
}

func (l *visitsLab) input() VisitsInput {
	return VisitsInput{From: l.id, Days: 7, Agreed: true, Devices: []VisitDevice{{MAC: kid, Name: "Phone <b>"}}}
}

func TestVisitsRouter(t *testing.T) {
	l := newVisitsLab(t)
	in := l.input()
	in.Agreed = false
	if err := l.m.SetVisits(t.Context(), in); code(err) != "visits_agree" || l.j.on {
		t.Fatal(err)
	}
	l.here = false
	if err := l.m.SetVisits(t.Context(), l.input()); err == nil || l.j.on || l.m.visitsState().From != "" {
		t.Fatal("it is on although nobody at home can see that", err)
	}
	l.here = true
	l.j.fail = router.ErrHistory
	if err := l.m.SetVisits(t.Context(), l.input()); code(err) != "rt_history" || l.m.visitsState().From != "" {
		t.Fatal(err)
	}
	l.j.fail = nil
	if err := l.m.SetVisits(t.Context(), l.input()); err != nil || !l.j.on {
		t.Fatal(err)
	}
	soon := time.Now().Add(time.Second)
	l.j.list = []router.Visit{
		{IP: "192.168.1.5", Site: "early.example", Time: time.Now().Add(-time.Hour)},
		{IP: "192.168.1.5", Site: "films.example", Time: soon},
		{MAC: kid, Site: "games.example", Time: soon},
		{IP: "192.168.1.6", Site: "private.example", Time: soon},
	}
	if err := l.m.tendJournal(t.Context(), l.id, true); err != nil {
		t.Fatal(err)
	}
	if got := l.sites(kid); !slices.Equal(got, []string{"films.example", "games.example"}) || l.sites(tab) != nil {
		t.Errorf("%q, %q", got, l.sites(tab))
	}
	s := l.m.visitsState()
	if s.State != "on" || s.URL == "" || s.Days != 7 {
		t.Errorf("%+v", s)
	}

	// What the family sees.
	r, err := http.Get(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if text := string(b); !strings.Contains(text, "Phone &lt;b&gt;") || strings.Contains(text, "films") || strings.Contains(text, "%!") {
		t.Error(text)
	}

	// The file is private, and the list goes on after a restart.
	l.m.visits.close()
	if st, err := os.Stat(l.m.visits.file); err != nil || st.Mode().Perm() != 0o600 && os.PathSeparator == '/' {
		t.Fatal(st, err)
	}
	l.m.visits.saved = savedVisits{}
	l.load()
	l.m.tendVisits()
	if got := l.sites(kid); len(got) != 2 || l.m.visitsState().URL != s.URL {
		t.Errorf("%q, %s", got, l.m.visitsState().URL)
	}

	// What is deleted does not come back from the router.
	for i := range l.j.list {
		l.j.list[i].Time = time.Now()
	}
	if err := l.m.ClearVisits(""); err != nil {
		t.Fatal(err)
	}
	l.m.tendJournal(t.Context(), l.id, true)
	if got := l.sites(kid); got != nil {
		t.Errorf("%q", got)
	}

	// Without the page, nothing is written down.
	l.here = false
	l.m.familyPage()
	l.j.list = []router.Visit{{MAC: kid, Site: "hidden.example", Time: time.Now().Add(time.Second)}}
	l.m.tendJournal(t.Context(), l.id, true)
	if got := l.sites(kid); got != nil || l.m.visitsState().State != "page" {
		t.Errorf("%q, %+v", got, l.m.visitsState())
	}
	l.here = true

	// The router is away when it is turned off: the clock ends it there later.
	l.r.err = router.ErrPassword
	if err := l.m.EndVisits(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(l.m.visits.file); !os.IsNotExist(err) {
		t.Error("the list is still there")
	}
	l.m.tendJournal(t.Context(), l.id, true)
	if l.m.routers.saved[0].Journal == nil || !l.j.on {
		t.Fatal("forgotten")
	}
	l.r.err = nil
	l.m.tendJournal(t.Context(), l.id, true)
	if l.j.on || l.m.routers.saved[0].Journal != nil || !slices.Equal(l.j.ended, []string{"before"}) {
		t.Errorf("%v %q", l.j.on, l.j.ended)
	}
	if _, err := http.Get(s.URL); err == nil {
		t.Error("the page is still there")
	}
}

func TestVisitsRemovedRouter(t *testing.T) {
	l := newVisitsLab(t)
	if err := l.m.SetVisits(t.Context(), l.input()); err != nil {
		t.Fatal(err)
	}
	if err := l.m.RemoveRouter(t.Context(), l.id, false); err != nil || l.j.on || l.m.visitsState().From != "" || l.m.visits.page != nil {
		t.Error(err, l.j.on)
	}
}

func TestVisitsHome(t *testing.T) {
	l := newVisitsLab(t)
	in := l.input()
	in.From = VisitsHome
	if err := l.m.SetVisits(t.Context(), in); code(err) != "visits_home" {
		t.Fatal(err)
	}
	v := &l.m.visits
	v.saved = savedVisits{From: VisitsHome, Days: 1, Devices: []VisitDevice{{MAC: kid, Name: "Phone"}}}
	ip, other := netip.MustParseAddr("192.168.1.5"), netip.MustParseAddr("192.168.1.6")
	v.macs = map[netip.Addr]string{ip: kid, other: tab}
	if err := l.m.familyPage(); err != nil {
		t.Fatal(err)
	}
	if v.listener(other) != nil || v.listener(netip.MustParseAddr("192.168.1.7")) != nil {
		t.Error("it listens to others")
	}
	v.listener(ip)("films.example")
	if got := l.sites(kid); !slices.Equal(got, []string{"films.example"}) {
		t.Errorf("%q", got)
	}
	late := v.listener(ip)
	l.m.EndVisits()
	late("late.example")
	if v.listener(ip) != nil || l.sites(kid) != nil {
		t.Error("it is still on")
	}
}

// TestVisitsUnseen: what is opened while nobody can see the page is not written
// down later either.
func TestVisitsUnseen(t *testing.T) {
	l := newVisitsLab(t)
	if err := l.m.SetVisits(t.Context(), l.input()); err != nil {
		t.Fatal(err)
	}
	v := &l.m.visits
	since := time.Now().Add(-time.Hour)
	v.mu.Lock()
	v.saved.Since, v.saved.Devices[0].Since = since, since
	v.mu.Unlock()
	l.here = false
	l.m.tendVisits()
	l.j.list = []router.Visit{{MAC: kid, Site: "hidden.example", Time: time.Now()}}
	time.Sleep(20 * time.Millisecond) // the clock of Windows takes steps
	l.here = true
	l.m.tendVisits()
	l.m.tendJournal(t.Context(), l.id, true)
	if got := l.sites(kid); got != nil {
		t.Errorf("without the page: %q", got)
	}
	// The computer was asleep.
	v.mu.Lock()
	v.page.up, v.page.beat = since, since
	v.mu.Unlock()
	v.add(kid, "asleep.example", time.Now())
	v.mu.Lock()
	v.page.touch(time.Now().Round(0))
	v.mu.Unlock()
	v.add(kid, "asleep.example", time.Now().Add(-time.Minute))
	if got := l.sites(kid); got != nil {
		t.Errorf("asleep: %q", got)
	}
	v.add(kid, "seen.example", time.Now())
	if got := l.sites(kid); len(got) != 1 {
		t.Errorf("%q", got)
	}
	// Another site can't read the page through its own name.
	r, _ := http.NewRequest("GET", l.m.visitsState().URL, nil)
	r.Host = "evil.example"
	if a, err := http.DefaultClient.Do(r); err != nil || a.StatusCode != http.StatusForbidden {
		t.Error(a, err)
	}
}

func TestVisitsLostAnswer(t *testing.T) {
	l := newVisitsLab(t)
	saved := func() (*string, bool) {
		l.m.routers.mu.Lock()
		defer l.m.routers.mu.Unlock()
		return l.m.routers.saved[0].Journal, l.m.routers.saved[0].JournalOn
	}
	l.j.lost = errors.New("lost")
	if err := l.m.SetVisits(t.Context(), l.input()); err == nil || l.m.visitsState().From != "" {
		t.Fatal(err)
	}
	if j, _ := saved(); l.j.on || j != nil {
		t.Error("the router goes on")
	}
	// Even the end does not get through: it is remembered.
	l.j.stuck = errors.New("stuck")
	l.m.SetVisits(t.Context(), l.input())
	if j, on := saved(); j == nil || *j != "before" || on {
		t.Fatal(j, on)
	}
	l.j.stuck = nil
	eventually(t, "the end", func() error {
		l.m.tendJournal(t.Context(), l.id, true)
		if j, _ := saved(); j != nil || l.j.on {
			return errors.New("it goes on")
		}
		return nil
	})
}

// If a router that keeps a journal cannot be reached, it stays with everything
// that was wanted of it.
func TestRemoveRouterStays(t *testing.T) {
	l := newVisitsLab(t)
	before := "before"
	s := l.m.routers.saved[0]
	s.Journal, s.Group.On = &before, true
	if err := l.m.PauseDevices(t.Context(), l.id, []string{tab}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	l.j.stuck = errors.New("stuck")
	if err := l.m.RemoveRouter(t.Context(), l.id, false); code(err) != "rt_left" {
		t.Fatal(err)
	}
	l.m.tend(t.Context(), l.id, true, true)
	if got := l.r.blocked(); !slices.Contains(got, tab) || !s.Group.On {
		t.Errorf("blocked %v, timetable %v", got, s.Group.On)
	}
}
