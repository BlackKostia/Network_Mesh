package netsetup

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tailscale/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.zx2c4.com/wintun"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"

	"network-mesh/internal/steer"
)

// CanSteer tells whether single programs can go their own way through an
// adapter for all of them.
const CanSteer = true

const (
	// ProgramsMTU is large, because no packet leaves the computer as it is.
	ProgramsMTU  = 9000
	programsPipe = `\\.\pipe\NetworkMeshPrograms`
	// lastResort is the metric of a route that nothing takes by itself. Windows
	// lets a socket use an adapter only if the adapter leads to the address.
	lastResort = 9000
	// The app repeats its order twice a minute. One that is silent for longer
	// hangs, and must not hold up the whole computer.
	silence = 2 * time.Minute
)

var (
	programsID = windows.GUID{Data1: 0x6f1d4a52, Data2: 0x90c3, Data3: 0x4b7e, Data4: [8]byte{0xa1, 0x5c, 0x2e, 0x77, 0x0b, 0x93, 0xd8, 0x47}}
	programsV4 = netip.MustParsePrefix("10.213.99.77/32")
	programsV6 = netip.MustParsePrefix("fd6f:1d4a:5290::77/128")
	// More specific than the two halves that many VPNs use, and less than the
	// networks around, which stay as they are.
	wholeV4 = prefixes("0.0.0.0/2", "64.0.0.0/2", "128.0.0.0/2", "192.0.0.0/2")
	wholeV6 = prefixes("2000::/4", "3000::/4")
)

func prefixes(l ...string) (out []netip.Prefix) {
	for _, s := range l {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

func validProgram(path string) bool {
	switch strings.ToLower(filepath.Base(path)) {
	case "svchost.exe", "network-mesh.exe", "network-mesh-cli.exe":
		return false // Windows' own services, and the way itself
	}
	return len(path) < 1000 && filepath.IsAbs(path) && filepath.Clean(path) == path && strings.EqualFold(filepath.Ext(path), ".exe") && !strings.HasPrefix(path, `\\`) &&
		!strings.ContainsFunc(path, func(r rune) bool { return r < ' ' })
}

// ProgramsOrder is what the app tells the service that holds the adapter.
type ProgramsOrder struct {
	// Ways are adapters that programs shall use, whatever else goes there.
	Ways []string `json:"ways"`
	// Programs are those that still have rules. The service forgets the others,
	// but adding one takes the administrator.
	Programs []Program `json:"programs"`
	// Idle leaves everything on its usual way.
	Idle bool `json:"idle"`
	// Home is how the devices at home go on: HomeApp, HomeRouter or nothing.
	Home string `json:"home,omitempty"`
	// Out are addresses that this computer reaches by its cable or Wi-Fi,
	// whatever else goes to the adapter.
	Out []netip.Addr `json:"out,omitempty"`
	// Copies are devices whose packets the app wants to see, although Windows
	// itself passes them on. Only those for the ports of DNS and HTTPS are copied.
	Copies []netip.Addr `json:"copies,omitempty"`
	// Names has the service bring questions about names to the app, see Asking.
	Names bool `json:"names,omitempty"`
}

const (
	// HomeApp brings their packets to the app.
	HomeApp = "app"
	// HomeRouter has Windows itself pass them on to the router.
	HomeRouter = "router"
	// maxOut is how many addresses go through the router.
	maxOut = 512
)

// OrderPrograms passes an order to the service.
func OrderPrograms(adapter io.Writer, o ProgramsOrder) bool {
	b, err := json.Marshal(o)
	if err != nil || len(b) > maxOrder {
		return false
	}
	_, err = adapter.Write(append([]byte{orderMark}, b...))
	return err == nil
}

// OpenPrograms connects this process to the adapter for programs.
func OpenPrograms() (io.ReadWriteCloser, error) {
	wait := 3 * time.Second
	c, err := winio.DialPipe(programsPipe, &wait)
	if err != nil {
		return nil, err
	}
	return newFrames(c), nil
}

func zero(p netip.Prefix) netip.Addr {
	if p.Addr().Is4() {
		return netip.IPv4Unspecified()
	}
	return netip.IPv6Unspecified()
}

func family(p netip.Prefix) winipcfg.AddressFamily {
	if p.Addr().Is4() {
		return windows.AF_INET
	}
	return windows.AF_INET6
}

func holdPrograms(a applied, fw *forwarder, stop <-chan struct{}) error {
	ad, err := wintun.CreateAdapter(ProgramsDevice, "Network_Mesh", &programsID)
	if err != nil {
		return err
	}
	defer ad.Close()
	freeNaming() // of a service that did not end properly
	luid := winipcfg.LUID(ad.LUID())
	for _, p := range []netip.Prefix{programsV4, programsV6} {
		err := retry(func() error {
			row, err := luid.IPInterface(family(p))
			if err != nil {
				return err
			}
			row.NLMTU, row.UseAutomaticMetric, row.Metric, row.SitePrefixLength = ProgramsMTU, false, 1, 0
			row.RouterDiscoveryBehavior, row.DadTransmits = winipcfg.RouterDiscoveryDisabled, 0
			row.ForwardingEnabled = a.Plan.Home != nil && p.Addr().Is4() // the answers for the devices at home
			return errors.Join(row.Set(), luid.SetIPAddressesForFamily(family(p), []netip.Prefix{p}))
		})
		if err != nil && p == programsV4 {
			return err
		} // IPv6 may be off in the whole system
	}
	g := &guards{plan: a, luid: uint64(luid)}
	defer g.close()
	if err := retry(g.sync); err != nil { // the filtering starts with Windows too
		return err
	}
	session, err := ad.StartSession(1 << 23)
	if err != nil {
		return err
	}
	defer session.End()
	ln, err := winio.ListenPipe(programsPipe, &winio.PipeConfig{
		SecurityDescriptor: fmt.Sprintf("D:P(A;;GA;;;SY)(A;;GRGW;;;%s)(A;;GRGW;;;%s)", a.SID, appService),
		InputBufferSize:    1 << 20, OutputBufferSize: 1 << 20,
	})
	if err != nil {
		return err
	}
	h := &hub{session: session}
	if a.Plan.Home != nil {
		h.allowed = []netip.Prefix{netip.MustParsePrefix(a.Plan.Home.Prefix)}
		fw.sync()
	}
	quit := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() { h.fromSystem(quit) })
	wg.Go(func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			if !fromApp(c) {
				c.Close()
				continue
			}
			h.servePrograms(c, luid, g, fw)
		}
	})
	for tick := time.NewTicker(3 * time.Second); ; {
		select {
		case <-tick.C:
			g.sync()
			fw.sync()
			continue
		case <-stop:
			tick.Stop()
		}
		break
	}
	close(quit)
	ln.Close()
	h.drop()
	wg.Wait()
	return nil
}

// fromApp reports whether a program of the same folder, which only
// administrators can change, is at the other end of a pipe. The
// traffic of the whole computer goes there, not only that of one user.
func fromApp(c net.Conn) bool {
	p, ok := c.(interface{ Fd() uintptr })
	if !ok {
		return false
	}
	var pid uint32
	if windows.GetNamedPipeClientProcessId(windows.Handle(p.Fd()), &pid) != nil {
		return false
	}
	own, err := os.Executable()
	return err == nil && strings.EqualFold(filepath.Dir(steer.Path(pid)), filepath.Dir(steer.Real(own)))
}

// guards keeps the rules of Windows up to date. A program that updates itself
// gets new files.
type guards struct {
	luid uint64

	mu    sync.Mutex
	plan  applied
	watch map[string]*steer.Watch
	have  []steer.Guarded
	done  bool
}

func (g *guards) home() *Home {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.plan.Plan.Home
}

// keep takes rules away that the user has removed.
func (g *guards) keep(wanted []Program) {
	g.mu.Lock()
	defer g.mu.Unlock()
	left := []Program{}
	for _, p := range g.plan.Plan.Programs {
		if i := slices.IndexFunc(wanted, func(w Program) bool { return w.Path == p.Path }); i >= 0 {
			p.Guard, p.Devices = p.Guard && wanted[i].Guard, wanted[i].Devices
			left = append(left, p)
		}
	}
	if slices.Equal(left, g.plan.Plan.Programs) {
		return
	}
	g.plan.Plan.Programs = left
	b, err := json.Marshal(g.plan)
	if err != nil {
		return
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, planKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return
	}
	defer k.Close()
	k.SetStringValue(planValue, string(b))
}

func (g *guards) sync() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.watch == nil {
		g.watch = map[string]*steer.Watch{}
	}
	device, _, _ := adapter(Device)
	var want []steer.Guarded
	for _, p := range g.plan.Plan.Programs {
		if !p.Guard {
			continue
		}
		w := g.watch[p.Path]
		if w == nil {
			w = steer.NewWatch(p.Path)
			g.watch[p.Path] = w
		}
		x := steer.Guarded{Adapters: []uint64{g.luid}}
		for _, f := range w.Files() {
			if validProgram(f) { // a link may have been turned to something else
				x.Files = append(x.Files, f)
			}
		}
		if p.Devices && device != 0 {
			x.Adapters = append(x.Adapters, uint64(device))
		}
		want = append(want, x)
	}
	if g.done && slices.EqualFunc(g.have, want, steer.Guarded.Equal) {
		return nil
	}
	if err := steer.Guard(want); err != nil {
		return err
	}
	g.have, g.done = want, true
	return nil
}

// close leaves the rules themselves in force.
func (g *guards) close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, w := range g.watch {
		w.Close()
	}
}

// servePrograms handles the app until it goes away. The routes exist only
// meanwhile, so that everything else goes the usual way without the app.
func (h *hub) servePrograms(c net.Conn, luid winipcfg.LUID, g *guards, fw *forwarder) {
	f := newFrames(c)
	h.mu.Lock()
	h.client = f
	h.mu.Unlock()
	orders := make(chan []byte, 4)
	var obeyed sync.WaitGroup
	cp := &copier{home: g.home(), send: func(b []byte) { f.Write(b) }}
	nm := newNaming(func(b []byte) { f.Write(b) })
	obeyed.Go(func() { leadPrograms(orders, luid, g, fw, cp, nm) })
	buf := make([]byte, 0xffff)
	for {
		n, err := f.Read(buf)
		if err != nil {
			break
		}
		if n > 1 && buf[0] == orderMark {
			select {
			case orders <- slices.Clone(buf[1:n]):
			default: // the app tells it again
			}
			continue
		}
		if n > 1 && buf[0] == askMark {
			nm.answer(buf[1:n])
			continue
		}
		if n > ProgramsMTU || !answers(buf[:n], h.allowed) {
			continue
		}
		if p, err := h.session.AllocateSendPacket(n); err == nil {
			copy(p, buf[:n])
			h.session.SendPacket(p)
		}
	}
	close(orders)
	obeyed.Wait()
	f.Close()
	nm.close()
	h.mu.Lock()
	h.client = nil
	h.mu.Unlock()
}

// answers reports whether a packet of the app is one that may arrive on the
// adapter: from somewhere outside, to the adapter's own address or a device at
// home.
func answers(b []byte, home []netip.Prefix) bool {
	var src, dst netip.Addr
	switch {
	case len(b) >= 20 && b[0]>>4 == 4:
		src, dst = netip.AddrFrom4([4]byte(b[12:16])), netip.AddrFrom4([4]byte(b[16:20]))
	case len(b) >= 40 && b[0]>>4 == 6:
		src, dst = netip.AddrFrom16([16]byte(b[8:24])), netip.AddrFrom16([16]byte(b[24:40]))
	default:
		return false
	}
	return (dst == programsV4.Addr() || dst == programsV6.Addr() || slices.ContainsFunc(home, func(p netip.Prefix) bool { return p.Contains(dst) && !p.Contains(src) })) && src.IsGlobalUnicast() && src != dst
}

type wayRoute struct {
	luid winipcfg.LUID
	dst  netip.Prefix
	next netip.Addr
}

// drop deletes the route, unless the VPN has put its own in the same place.
func (r wayRoute) drop() {
	if row, err := r.luid.Route(r.dst, r.next); err == nil && row.Metric >= lastResort {
		row.Delete()
	}
}

// settling is how long a VPN has for its own routes before it counts as one
// without.
const settling = 3 * time.Second

// leadPrograms sends everything to the adapter from the first order until there
// are no more.
func leadPrograms(orders <-chan []byte, luid winipcfg.LUID, g *guards, fw *forwarder, cp *copier, nm *naming) {
	on := map[netip.Prefix]bool{}
	lead := func(want bool, l []netip.Prefix) {
		for _, p := range l {
			switch {
			case want && !on[p]:
				on[p] = luid.AddRoute(p, zero(p), 0) == nil
			case !want && on[p]:
				luid.DeleteRoute(p, zero(p))
				delete(on, p)
			}
		}
	}
	out := map[wayRoute]bool{}
	direct := func(want []wayRoute) {
		for r := range out {
			if !slices.Contains(want, r) {
				r.luid.DeleteRoute(r.dst, r.next)
				delete(out, r)
			}
		}
		for _, r := range want {
			// One that is there already belongs to somebody else and does the same.
			if !out[r] && r.luid.AddRoute(r.dst, r.next, 0) == nil {
				out[r] = true
			}
		}
	}
	added, since := map[wayRoute]bool{}, map[wayRoute]time.Time{}
	defer func() {
		nm.lead(false)
		cp.lead(false, nil)
		fw.lead("")
		direct(nil)
		lead(false, wholeV4)
		lead(false, wholeV6)
		for r := range added {
			r.drop()
		}
	}()
	o, heard := ProgramsOrder{Idle: true}, time.Now()
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if time.Since(heard) > silence {
				o = ProgramsOrder{Idle: true}
			}
		case b, ok := <-orders:
			if !ok {
				return
			}
			var next ProgramsOrder
			if json.Unmarshal(b, &next) != nil {
				continue
			}
			o, heard = next, time.Now()
			g.keep(o.Programs)
			g.sync()
		}
		ways := o.Ways
		if o.Idle {
			ways = nil
		}
		want, seen := map[wayRoute]bool{}, map[wayRoute]time.Time{}
		for _, r := range missingWays(ways, added) {
			seen[r] = since[r]
			if seen[r].IsZero() {
				seen[r] = time.Now()
			}
			if !added[r] && time.Since(seen[r]) < settling {
				continue
			}
			// If it fails, the next look tries again.
			if added[r] || r.luid.AddRoute(r.dst, r.next, lastResort) == nil {
				want[r] = true
			}
		}
		for r := range added {
			if !want[r] {
				r.drop()
			}
		}
		added, since = want, seen
		// Before anything goes to the adapter, or the VPNs would break off.
		direct(waysOut(o, g.home()))
		fw.lead(o.Home)
		cp.lead(o.Home == HomeRouter, o.Copies)
		lead(!o.Idle, wholeV4)
		// Without IPv6 on the computer, programs would try it in vain.
		lead(!o.Idle && hasV6(), wholeV6)
		nm.lead(o.Names && !o.Idle)
	}
}

// waysOut are the routes of what must not go to the adapter, because it could not
// leave from there: Windows does not care which adapter a socket is bound to, once
// that one passes on packets of others.
func waysOut(o ProgramsOrder, home *Home) (out []wayRoute) {
	if o.Idle {
		return nil
	}
	var card winipcfg.LUID
	if home != nil {
		card, _, _ = adapter(home.Iface)
	}
	for _, a := range o.Out[:min(len(o.Out), maxOut)] {
		if !Outside(a) {
			continue
		}
		if r, ok := byCard(a, card); ok {
			out = append(out, r)
		}
	}
	return out
}

// byCard is the route to an address past all VPNs: through a cable, Wi-Fi or a
// modem, or the card of the home network, whatever that is.
func byCard(a netip.Addr, home winipcfg.LUID) (way wayRoute, ok bool) {
	table, err := winipcfg.GetIPForwardTable2(windows.AF_INET)
	if err != nil {
		return way, false
	}
	best := uint64(math.MaxUint64)
	for i := range table {
		r := &table[i]
		p, next := r.DestinationPrefix.Prefix(), r.NextHop.Addr()
		// VPNs lead to nobody, or use two halves.
		if !p.IsValid() || p.Bits() != 0 || !next.Is4() || next.IsUnspecified() || r.Metric >= lastResort {
			continue
		}
		row, err := r.InterfaceLUID.Interface()
		if err != nil || r.InterfaceLUID != home && !slices.Contains(cards, row.Type) || Ours(row.Alias()) {
			continue
		}
		on, err := r.InterfaceLUID.IPInterface(windows.AF_INET)
		if err != nil || !on.Connected {
			continue
		}
		if m := uint64(r.Metric) + uint64(on.Metric); m < best {
			best, way, ok = m, wayRoute{r.InterfaceLUID, netip.PrefixFrom(a, 32), next}, true
		}
	}
	return way, ok
}

var cards = []winipcfg.IfType{winipcfg.IfTypeEthernetCSMACD, winipcfg.IfTypeIEEE80211, winipcfg.IfTypeWwanpp, winipcfg.IfTypeWwanpp2}

// CardTo is the index of the card by which an address can be reached past all VPNs,
// or 0. home is the index of the card of the home network, or 0.
func CardTo(a netip.Addr, home int) uint32 {
	luid, err := winipcfg.LUIDFromIndex(uint32(home))
	if err != nil {
		luid = 0
	}
	way, ok := byCard(a, luid)
	if !ok {
		return 0
	}
	i, err := way.luid.Interface()
	if err != nil {
		return 0
	}
	return i.InterfaceIndex
}

func hasV6() bool {
	table, err := winipcfg.GetIPForwardTable2(windows.AF_INET6)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(table, func(r winipcfg.MibIPforwardRow2) bool {
		p := r.DestinationPrefix.Prefix()
		if !p.IsValid() || p.Bits() > 3 || r.Metric >= lastResort {
			return false
		}
		i, err := net.InterfaceByIndex(int(r.InterfaceIndex))
		return err == nil && !Ours(i.Name)
	})
}

// missingWays finds adapters of VPNs that do not lead to the whole internet by
// themselves, and how they could.
func missingWays(names []string, added map[wayRoute]bool) (out []wayRoute) {
	for _, n := range names {
		luid, index, ok := adapter(n)
		if !ok || Ours(n) {
			continue
		}
		i, err := luid.Interface()
		if err != nil || i.InterfaceAndOperStatusFlags&winipcfg.IAOSFHardwareInterface != 0 {
			continue // a cable or Wi-Fi has its own router
		}
		for _, all := range prefixes("0.0.0.0/0", "::/0") {
			table, err := winipcfg.GetIPForwardTable2(family(all))
			if err != nil {
				continue
			}
			r, has, used := wayRoute{luid, all, zero(all)}, false, false
			for _, t := range table {
				if t.InterfaceIndex != index {
					continue
				}
				next := t.NextHop.Addr()
				used = used || !t.DestinationPrefix.Prefix().Addr().IsMulticast() && !t.DestinationPrefix.Prefix().Addr().IsLinkLocalUnicast()
				if t.DestinationPrefix.Prefix().Bits() <= 1 && (t.Metric < lastResort || !added[wayRoute{luid, all, next}]) {
					has = true
				}
				if next.IsValid() && !next.IsUnspecified() {
					r.next = next // OpenVPN has a router inside
				}
			}
			if used && !has {
				out = append(out, r)
			}
		}
	}
	return out
}

// Greedy lists running WireGuard networks that keep all other adapters from
// being used. WireGuard for Windows does so when a network takes everything.
func Greedy() []string { return wireguards(0) }

// Whole lists running WireGuard networks that have the whole internet, also
// those that let other adapters be used: they have it as two halves.
func Whole() []string { return wireguards(1) }

// wireguards lists those with a route that is at most so narrow.
func wireguards(bits int) (out []string) {
	table, err := winipcfg.GetIPForwardTable2(windows.AF_INET)
	if err != nil {
		return nil
	}
	for i := range table {
		r := &table[i]
		if p := r.DestinationPrefix.Prefix(); !p.IsValid() || p.Bits() > bits || r.Metric >= lastResort {
			continue
		}
		if w, err := r.InterfaceLUID.Interface(); err == nil && strings.HasPrefix(w.Description(), "WireGuard") && !slices.Contains(out, w.Alias()) {
			out = append(out, w.Alias())
		}
	}
	return out
}

// Usual returns the index of the adapter that would lead to an address if the
// one for programs did not exist, or 0.
func Usual(dst netip.Addr) uint32 { return UsualBut(dst) }

// UsualBut does so as if some more adapters did not exist.
func UsualBut(dst netip.Addr, but ...uint32) uint32 {
	return usualWay(func(r usualRoute) bool { return !slices.Contains(but, r.index) && r.dst.Contains(dst) })
}

// UsualOut returns the index of the adapter that leads to the whole internet.
func UsualOut() uint32 {
	return usualWay(func(r usualRoute) bool { return r.dst.Addr().Is4() && r.dst.Bits() <= 1 })
}

func usualWay(fits func(usualRoute) bool) uint32 {
	usual.Lock()
	defer usual.Unlock()
	if time.Since(usual.at) > time.Second {
		usual.at, usual.routes = time.Now(), nil
		for _, f := range []winipcfg.AddressFamily{windows.AF_INET, windows.AF_INET6} {
			own := map[uint32]uint32{} // metrics of adapters
			if l, err := winipcfg.GetIPInterfaceTable(f); err == nil {
				for _, i := range l {
					if i.Connected {
						own[i.InterfaceIndex] = i.Metric
					}
				}
			}
			table, err := winipcfg.GetIPForwardTable2(f)
			if err != nil {
				continue
			}
			for i := range table {
				r := &table[i]
				m, up := own[r.InterfaceIndex]
				if p := r.DestinationPrefix.Prefix(); up && p.IsValid() {
					if ifc, err := net.InterfaceByIndex(int(r.InterfaceIndex)); err == nil && ifc.Name != ProgramsDevice {
						usual.routes = append(usual.routes, usualRoute{p, r.InterfaceIndex, r.Metric + m})
					}
				}
			}
		}
		slices.SortStableFunc(usual.routes, func(a, b usualRoute) int {
			if a.dst.Bits() != b.dst.Bits() {
				return b.dst.Bits() - a.dst.Bits()
			}
			return int(int64(a.metric) - int64(b.metric))
		})
	}
	for _, r := range usual.routes {
		if fits(r) {
			return r.index
		}
	}
	return 0
}

type usualRoute struct {
	dst    netip.Prefix
	index  uint32
	metric uint32
}

var usual struct {
	sync.Mutex
	at     time.Time
	routes []usualRoute
}

// WayTo returns the name of the adapter that leads to an address if the one for
// programs is in the way. Otherwise the system itself knows.
func WayTo(dst netip.Addr) (string, bool) {
	if _, err := net.InterfaceByName(ProgramsDevice); err != nil {
		return "", false
	}
	i, err := net.InterfaceByIndex(int(Usual(dst)))
	if err != nil {
		return "", true
	}
	return i.Name, true
}

// Bind makes a socket use one adapter whatever the routes say.
func Bind(fd uintptr, v4 bool, index uint32) error {
	const unicastIf = 31 // the same for IPv4 and IPv6
	if !v4 {
		return windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IPV6, unicastIf, int(index))
	}
	var b [4]byte // IPv4 wants it in network byte order
	binary.BigEndian.PutUint32(b[:], index)
	return windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IP, unicastIf, int(binary.NativeEndian.Uint32(b[:])))
}
