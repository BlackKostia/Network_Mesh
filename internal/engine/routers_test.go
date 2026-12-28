package engine

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"slices"
	"testing"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/router"
	"network-mesh/internal/vault"
)

const kid, tab = "02:11:22:33:44:55", "02:aa:bb:cc:dd:ee"

// testRouter keeps what a router would.
type testRouter struct {
	clients []router.Client
	err     error // of every sign-in
	refuse  error // of every block
	deaf    bool  // says yes and does nothing
	unknown bool  // blocks only devices that it knows
	opened  int
	undo    []string
}

func (r *testRouter) Model() string { return "Test 1" }
func (r *testRouter) Close()        {}
func (r *testRouter) Clients(context.Context) ([]router.Client, error) {
	return slices.Clone(r.clients), nil
}
func (r *testRouter) set(mac string, b bool) {
	for i := range r.clients {
		if r.clients[i].MAC == mac && !r.deaf {
			r.clients[i].Blocked = b
		}
	}
}
func (r *testRouter) Block(_ context.Context, c router.Client, _ time.Time) (string, error) {
	if r.refuse != nil {
		return "", r.refuse
	}
	if r.unknown && !slices.ContainsFunc(r.clients, func(x router.Client) bool { return x.MAC == c.MAC }) {
		return "", router.ErrUnknown
	}
	r.set(c.MAC, true)
	return "was", nil
}
func (r *testRouter) Unblock(_ context.Context, c router.Client, undo string) error {
	r.set(c.MAC, false)
	r.undo = append(r.undo, undo)
	return nil
}
func (r *testRouter) blocked() (out []string) {
	for _, c := range r.clients {
		if c.Blocked {
			out = append(out, c.MAC)
		}
	}
	return
}

type routerLab struct {
	*testing.T
	m   *Manager
	r   *testRouter
	id  string
	now time.Time
	mac byte // the last of the router's address
}

func newRouterLab(t *testing.T) *routerLab {
	l := &routerLab{T: t, r: &testRouter{clients: []router.Client{{MAC: kid, IP: "192.168.1.5", Name: "Phone", Online: true}, {MAC: tab, IP: "192.168.1.6", Online: true}}},
		now: time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local), mac: 1} // a Monday
	l.m = &Manager{dir: t.TempDir(), ctx: t.Context()}
	l.start()
	id, err := l.m.SaveRouter(t.Context(), RouterInput{Host: "192.168.1.1", Kind: "tplink", Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	l.id = id
	return l
}

func (l *routerLab) start() {
	l.m.secrets.vault = vault.Open(l.m.dir, false)
	if err := l.m.loadRouters(); err != nil {
		l.Fatal(err)
	}
	ip := netip.MustParseAddr("192.168.1.1")
	l.m.routers.now = func() time.Time { return l.now }
	l.m.routers.macs = func() (map[netip.Addr]neighbor, []netip.Addr) {
		return map[netip.Addr]neighbor{ip: {"wlan0", ip, [6]byte{2, 0, 0, 0, 0, l.mac}}}, []netip.Addr{ip}
	}
	l.m.routers.open = func(context.Context, *router.Login) (router.Router, error) {
		l.r.opened++
		return l.r, l.r.err
	}
}

// at moves the clock and lets the program look at it.
func (l *routerLab) at(day, hour, min int, blocked ...string) {
	l.Helper()
	l.now = time.Date(2026, 12, day, hour, min, 0, 0, time.Local)
	l.m.tend(l.Context(), l.id, false, false)
	if got := l.r.blocked(); !slices.Equal(got, blocked) {
		l.Fatalf("%d. %d:%02d: blocked %v, not %v", day, hour, min, got, blocked)
	}
}

func code(err error) string {
	var e *config.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestPause(t *testing.T) {
	l := newRouterLab(t)
	if err := l.m.PauseDevices(t.Context(), l.id, []string{kid}, l.now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	c := l.m.routers.states()[0].Clients[0]
	if !c.Paused || !c.Blocked || c.Until == nil || c.New {
		t.Fatalf("%+v", c)
	}
	n := l.r.opened
	l.at(21, 13, 59, kid)
	if l.r.opened != n {
		t.Error("signed in without a reason")
	}
	// The program was closed meanwhile.
	l.m = &Manager{dir: l.m.dir, ctx: t.Context()}
	l.start()
	l.at(21, 14, 0)
	if !slices.Equal(l.r.undo, []string{"was"}) {
		t.Errorf("undo %q", l.r.undo)
	}
	if err := l.m.PauseDevices(t.Context(), l.id, []string{kid, tab}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	l.at(28, 3, 0, kid, tab)
	if err := l.m.ResumeDevices(t.Context(), l.id, []string{tab}); err != nil {
		t.Fatal(err)
	}
	l.at(28, 3, 1, kid)
	if err := l.m.RemoveRouter(t.Context(), l.id, false); err != nil || len(l.r.blocked()) != 0 {
		t.Fatal(err, l.r.blocked())
	}
}

func TestTimetable(t *testing.T) {
	l := newRouterLab(t)
	g := RouterGroup{On: true, From: "22:00", To: "07:00", Days: []int{0, 1, 2, 3, 4}, Devices: []string{kid}, New: true}
	if err := l.m.SetRouterGroup(t.Context(), l.id, g); err != nil {
		t.Fatal(err)
	}
	l.at(21, 21, 59)
	l.at(21, 22, 0, kid)
	l.at(22, 6, 59, kid)
	l.at(22, 7, 0)
	l.at(24, 23, 0, kid) // Thursday
	// Enabled for tonight only.
	if err := l.m.ResumeDevices(t.Context(), l.id, []string{kid}); err != nil {
		t.Fatal(err)
	}
	l.at(25, 5, 0)
	l.at(25, 23, 0)      // Friday is free
	l.at(27, 22, 0, kid) // Sunday
	// The phone comes back with another address.
	const other = "02:77:77:77:77:77"
	l.r.clients = append(l.r.clients, router.Client{MAC: other, IP: "192.168.1.9"})
	l.at(27, 22, 6, kid, other)
	// A pause that is longer than the night.
	if err := l.m.PauseDevices(t.Context(), l.id, []string{kid}, l.now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	l.at(28, 7, 0, kid)
	g.On = false
	if err := l.m.SetRouterGroup(t.Context(), l.id, g); err != nil {
		t.Fatal(err)
	}
	l.at(28, 22, 5, kid)
	l.at(28, 22, 7)
	for _, bad := range []RouterGroup{{From: "25:00", To: "07:00"}, {From: "7:00", To: "08:00"}, {From: "07:00", To: "07:00"}, {On: true, From: "07:00", To: "08:00"}} {
		if err := l.m.SetRouterGroup(t.Context(), l.id, bad); err == nil {
			t.Errorf("%+v was taken", bad)
		}
	}
	day := RouterGroup{On: true, From: "14:00", To: "16:00", Days: []int{1}}
	for h, want := range map[int]bool{13: false, 14: true, 15: true, 16: false} {
		if _, in := day.window(time.Date(2026, 12, 21, h, 0, 0, 0, time.Local)); in != want {
			t.Error(h, in)
		}
	}
}

func TestRouterTrouble(t *testing.T) {
	l := newRouterLab(t)
	pause := func() string {
		return code(l.m.PauseDevices(t.Context(), l.id, []string{kid}, time.Time{}))
	}
	paused := func() bool { return l.m.routers.states()[0].Clients[0].Paused }
	l.r.refuse = router.ErrRules
	if c := pause(); c != "rt_rules" || paused() {
		t.Error(c, paused())
	}
	l.r.refuse, l.r.deaf = nil, true
	if c := pause(); c != "rt_ignored" || paused() {
		t.Error(c, paused())
	}
	l.r.deaf = false

	// Another router with the same address must not see the password.
	n := l.r.opened
	l.mac = 2
	if c := pause(); c != "rt_away" || paused() || l.r.opened != n {
		t.Error(c, paused(), l.r.opened-n)
	}
	l.mac = 1
	if c := pause(); c != "" || !paused() {
		t.Error(c, paused())
	}
	// A wrong password is tried once.
	l.r.err = router.ErrPassword
	n = l.r.opened
	if c := code(l.m.ResumeDevices(t.Context(), l.id, []string{kid})); c != "rt_password" {
		t.Error(c)
	}
	for i := range 20 {
		l.at(22+i/10, i%10, 0, kid)
	}
	if l.r.opened != n+1 {
		t.Errorf("%d tries with a wrong password", l.r.opened-n)
	}
	if err := l.m.RemoveRouter(t.Context(), l.id, false); code(err) != "rt_left" {
		t.Error(err)
	}
	l.r.err = nil
	if _, err := l.m.SaveRouter(t.Context(), RouterInput{ID: l.id, Host: "192.168.1.1", Kind: "tplink", Password: "new"}); err != nil {
		t.Fatal(err)
	}
	l.at(25, 1, 0)

	// Somebody unblocks a device in the router itself.
	pause()
	l.r.set(kid, false)
	if err := l.m.LookRouter(t.Context(), l.id, false); err != nil || len(l.r.blocked()) != 1 {
		t.Error(err, l.r.blocked())
	}
	if _, err := l.m.SaveRouter(t.Context(), RouterInput{ID: l.id, Host: "192.168.7.7", Kind: "tplink"}); code(err) != "rt_password_new" {
		t.Error("the saved password would go elsewhere:", err)
	}
	if _, err := l.m.SaveRouter(t.Context(), RouterInput{Host: "192.168.1.1", Kind: "tpcgi", Password: "a\nb"}); code(err) != "rt_characters" {
		t.Error(err)
	}
	if _, err := l.m.SaveRouter(t.Context(), RouterInput{Host: "8.8.8.8", Kind: "tplink"}); code(err) != "rt_host" {
		t.Error(err)
	}
	if err := l.m.PauseDevices(t.Context(), l.id, []string{"02:00:00:00:00:01"}, time.Time{}); code(err) != "rt_own" {
		t.Error("paused the router:", err)
	}
	// Windows has no such bits: there the folder of the user guards the file, as it does the settings.
	if st, _ := os.Stat(sealedFile(l.m.dir, "routers")); st.Mode().Perm() != 0o600 && os.PathSeparator == '/' {
		t.Error(st.Mode())
	}
	os.Remove(sealedFile(l.m.dir, "routers"))
	os.WriteFile(plainFile(l.m.dir, "routers"), []byte("{"), 0o600)
	l.m.routers.saved = nil
	l.start()
	if _, err := os.Stat(plainFile(l.m.dir, "routers")); !os.IsNotExist(err) || len(l.m.routers.states()) != 0 {
		t.Error("a damaged file with passwords stays:", err)
	}
}

// The saved password goes only to the same router in the same way.
func TestRouterPassword(t *testing.T) {
	l := newRouterLab(t)
	save := func(in RouterInput) string {
		t.Helper()
		in.Host = "192.168.1.1"
		n := l.r.opened
		_, err := l.m.SaveRouter(t.Context(), in)
		if err != nil && l.r.opened != n {
			t.Error("signed in all the same")
		}
		return code(err)
	}
	var got router.Login
	open := l.m.routers.open
	l.m.routers.open = func(ctx context.Context, x *router.Login) (router.Router, error) {
		got = *x
		x.HostKey, x.Base, x.Variant = "key", "https://192.168.1.1", "v"
		return open(ctx, x)
	}
	if c := save(RouterInput{ID: l.id, Kind: "tplink", Password: "typed"}); c != "" {
		t.Fatal(c)
	}
	if c := save(RouterInput{ID: l.id, Kind: "tplink", Name: "Home"}); c != "" || got.Password != "typed" || got.HostKey != "key" || got.Base == "" || got.Variant != "v" {
		t.Error("the key is forgotten:", c, got.HostKey, got.Base)
	}
	if c := save(RouterInput{ID: l.id, Kind: "tplink", Password: "typed"}); c != "" || got.HostKey != "" || got.Base != "" {
		t.Error("a typed password does not take a new key:", c)
	}
	if c := save(RouterInput{ID: l.id, Kind: "asus"}); c != "rt_password_new" {
		t.Error("another kind:", c)
	}
	l.mac = 2
	if c := save(RouterInput{ID: l.id, Kind: "tplink"}); c != "rt_away" || l.m.routers.saved[0].MAC != "02:00:00:00:00:01" {
		t.Error("another router with this address:", c)
	}
	l.m.routers.macs = func() (map[netip.Addr]neighbor, []netip.Addr) { return nil, nil }
	if c := save(RouterInput{ID: l.id, Kind: "tplink", Password: "typed"}); c != "rt_away" {
		t.Error("a router that is not among the neighbours:", c)
	}
	// One without a known hardware address, as an old file could have it.
	l.start()
	l.mac, l.m.routers.saved[0].MAC = 1, ""
	n := l.r.opened
	if err := l.m.PauseDevices(t.Context(), l.id, []string{kid}, time.Time{}); code(err) != "rt_away" || l.r.opened != n {
		t.Error("signed in to an unknown router:", err)
	}
}

// near puts neighbours next to the router: address and hardware address.
func (l *routerLab) near(more ...neighbor) {
	old := l.m.routers.macs
	l.m.routers.macs = func() (map[netip.Addr]neighbor, []netip.Addr) {
		list, gates := old()
		for _, x := range more {
			list[x.ip] = x
		}
		return list, gates
	}
}

func TestDevicesBehindRepeater(t *testing.T) {
	l := newRouterLab(t)
	const tplink = "f4:f2:6d:00:00:24"
	mac := [6]byte{0xf4, 0xf2, 0x6d, 0, 0, 0x24}
	at := func(s string) neighbor { return neighbor{"wlan0", netip.MustParseAddr(s), mac} }
	l.r.clients = []router.Client{{MAC: tplink, IP: "192.168.1.105", Online: true}, {MAC: tab, Blocked: true}}
	if err := l.m.LookRouter(t.Context(), l.id, false); err != nil {
		t.Fatal(err)
	}
	l.near(at("192.168.1.105"), at("192.168.1.7"), neighbor{"wlan0", netip.MustParseAddr("192.168.1.9"), [6]byte{2, 0xaa, 0xbb, 0xcc, 0xdd, 0xee}})
	c := l.m.routers.states()[0].Clients
	if !slices.Equal(c[0].Also, []string{"192.168.1.7"}) || c[0].Near.Through || c[0].Near.Maker != "TP-Link" {
		t.Errorf("%+v", c[0])
	}
	if c[1].IP != "192.168.1.9" || !c[1].Online || !c[1].Blocked || len(c[1].Also) > 0 {
		t.Errorf("a blocked device with its own address: %+v", c[1])
	}
	// Once the second router is known, its hardware address says nothing about
	// the maker of the device.
	l.m.nearby.boxes = []box{{"if:wlan0", "192.168.1.7", mac}}
	if c := l.m.routers.states()[0].Clients[0]; !c.Near.Through || c.Near.Maker != "" {
		t.Errorf("%+v", c)
	}
}

func TestRouterInternet(t *testing.T) {
	l := newRouterLab(t)
	asked, answer := 0, "yes"
	l.m.routers.out = func(_ context.Context, iface string) string {
		if asked++; iface != "wlan0" {
			t.Errorf("asked through %q", iface)
		}
		return answer
	}
	look := func(want string, times int) {
		t.Helper()
		if err := l.m.LookRouter(t.Context(), l.id, true); err != nil {
			t.Fatal(err)
		}
		if got := l.m.routers.states()[0].Internet; got != want || asked != times {
			t.Errorf("%q after %d questions, not %q after %d", got, asked, want, times)
		}
	}
	look("yes", 1)
	answer = "no"
	look("yes", 1) // not so often
	l.now = l.now.Add(internetEvery)
	look("no", 2)
	answer = "yes"
	l.now = l.now.Add(outageEvery)
	look("yes", 3)
	l.mac = 2 // another router at the same address
	if got := l.m.routers.states()[0].Internet; got != "" {
		t.Errorf("%q is about another router", got)
	}
}

func TestHasIPv6(t *testing.T) {
	for addr, want := range map[string]bool{"192.168.1.5/24": false, "fd00::5/64": false, "2001:db8::5/64": true} {
		if got := hasIPv6([]sysAddr{{"wlan0", netip.MustParsePrefix(addr)}}, "wlan0"); got != want {
			t.Errorf("%s: %v", addr, got)
		}
	}
	if hasIPv6([]sysAddr{{"wg0", netip.MustParsePrefix("2001:db8::5/64")}}, "wlan0") {
		t.Error("IPv6 of another network")
	}
}
