package netsetup

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/tailscale/go-winio"
	"github.com/tailscale/wf"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"golang.zx2c4.com/wintun"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
	pinned "tailscale.com/tsconst/wintun"
	"tailscale.com/util/winutil/gp"

	"network-mesh/internal/elevate"
	"network-mesh/internal/steer"
)

// Only the administrator can open an adapter in Windows. So a small service
// holds it and passes its packets to the app through a named pipe that only
// this user can open. The service decides nothing: it reads its plan from a
// part of the registry that only administrators can write.
const (
	serviceName = "NetworkMeshNet"
	pipeName    = `\\.\pipe\NetworkMeshNet`
	planKey     = `SOFTWARE\Network_Mesh`
	planValue   = "Net"
	// The adapters that forward packets because of the service, so that a
	// service that did not end properly leaves nothing behind.
	forwardValue = "Forwarding"
	mtu          = 1500
)

type applied struct {
	SID  string `json:"sid"` // who may use the adapter
	Plan Plan   `json:"plan"`
}

func readApplied() (a applied, err error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, planKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return a, err
	}
	defer k.Close()
	s, _, err := k.GetStringValue(planValue)
	if err == nil {
		err = json.Unmarshal([]byte(s), &a)
	}
	return a, err
}

func mySID() string {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return ""
	}
	return u.User.Sid.String()
}

// serviceSID is the account of a service, which Windows makes from its name.
func serviceSID(name string) string {
	var b []byte
	for _, c := range utf16.Encode([]rune(strings.ToUpper(name))) {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	sum := sha1.Sum(b)
	out := "S-1-5-80"
	for i := 0; i < len(sum); i += 4 {
		out += fmt.Sprintf("-%d", binary.LittleEndian.Uint32(sum[i:]))
	}
	return out
}

// appService runs the app itself in the background, if the user wants that.
var appService = serviceSID("TailscaleMany")

// Supported reports whether this system can carry out plans.
func Supported() bool { return true }

// Applied returns the plan that is in effect for this user.
func Applied() Plan {
	a, err := readApplied()
	if me := mySID(); err != nil || a.SID != me && me != appService {
		return Plan{}
	}
	return a.Plan
}

// NeedsRedirect is about low ports, which anybody may open in Windows.
func NeedsRedirect(uint16) bool { return false }

func validIface(name string) bool {
	return name != "" && len(name) <= 256 && !strings.ContainsFunc(name, func(r rune) bool { return r < ' ' })
}

// Protected reports whether only administrators can replace exe.
func Protected(exe string) bool { return elevate.Protected(exe) }

// Request asks for the administrator's confirmation and applies the plan.
func Request(exe string, plan Plan) error {
	if !Protected(exe) {
		return ErrNotInstalled
	}
	b, err := json.Marshal(applied{mySID(), plan})
	if err != nil {
		return err
	}
	_, err = elevate.Run(exe, "helper", "net", base64.StdEncoding.EncodeToString(b))
	return err
}

// RequestSudo is Request for a terminal.
func RequestSudo(exe string, plan Plan) error { return Request(exe, plan) }

// HelperArg replaces the plan in effect. It runs as administrator.
func HelperArg(arg string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if !Protected(exe) {
		return ErrNotInstalled
	}
	var a applied
	if arg != "remove" { // which the uninstaller says
		b, err := base64.StdEncoding.DecodeString(arg)
		if err != nil {
			return err
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&a); err != nil {
			return err
		}
		if _, err := windows.StringToSid(a.SID); err != nil {
			return err
		}
		if err := a.Plan.Check(); err != nil {
			return err
		}
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	if err := removeService(m); err != nil {
		if arg == "remove" { // nobody would come back to free the programs
			err = errors.Join(err, steer.Guard(nil), guardHome(nil))
			freeNaming()
		}
		return err
	}
	resetForwarding() // if the service could not
	freeNaming()
	closed := a.Plan.Home
	if !HomeWorks {
		closed = nil
	}
	if err := guardHome(closed); err != nil {
		return err
	}
	setHosts(nil)
	if !slices.ContainsFunc(a.Plan.Programs, func(p Program) bool { return p.Guard }) {
		if err := steer.Guard(nil); err != nil {
			return err
		}
	}
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, planKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	if a.Plan.Empty() {
		if err := k.DeleteValue(planValue); !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := FetchWintun(exe, 90*time.Second); err != nil {
		return fmt.Errorf("network driver: %w", err)
	}
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err := k.SetStringValue(planValue, string(b)); err != nil {
		return err
	}
	s, err := m.CreateService(serviceName, exe, mgr.Config{
		DisplayName: "Network_Mesh adapter",
		Description: "Virtual network adapter for the bridges of Network_Mesh",
		StartType:   mgr.StartAutomatic,
	}, "netservice")
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 5 * time.Second}}, 86400); err != nil {
		return err
	}
	if err := s.SetRecoveryActionsOnNonCrashFailures(true); err != nil {
		return err
	}
	if err := s.Start(); err != nil {
		return err
	}
	// The plan is in effect once the adapter is there. That of programs is only
	// open to the app after no guarded program can go past it.
	there := func(name string, wanted bool) bool {
		_, err := net.InterfaceByName(name)
		return !wanted || err == nil
	}
	open := func() bool {
		l, _ := os.ReadDir(`\\.\pipe\`)
		return slices.ContainsFunc(l, func(f os.DirEntry) bool { return `\\.\pipe\`+f.Name() == programsPipe })
	}
	for range 80 {
		time.Sleep(250 * time.Millisecond)
		if there(Device, a.Plan.Addr != "") && (!a.Plan.steers() || open()) {
			return nil
		}
	}
	k.DeleteValue(planValue)
	// Without the plan nothing would ever take the rules of the guard away.
	return errors.Join(errors.New("the network adapter did not appear"), removeService(m), steer.Guard(nil), guardHome(nil))
}

func removeService(m *mgr.Mgr) error {
	s, err := m.OpenService(serviceName)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	}
	if err != nil {
		return err
	}
	s.Control(svc.Stop)
	for range 60 {
		if st, err := s.Query(); err != nil || st.State == svc.Stopped {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	err = s.Delete()
	s.Close()
	// Deletion completes when the last handle is closed.
	for range 40 {
		s, oerr := m.OpenService(serviceName)
		if oerr != nil {
			break
		}
		s.Close()
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

// FetchWintun gets the driver for the adapters of this program, unless it is
// there. exe is this program in its protected folder.
func FetchWintun(exe string, wait time.Duration) error {
	return FetchDriver(filepath.Join(filepath.Dir(exe), "wintun.dll"), pinned.URL, pinned.SHA256, "wintun/bin/%s/wintun.dll", wait)
}

// FetchDriver gets a signed driver from its author, unless it is there. The
// checksum of the archive is part of this program. In member, %s stands for the
// kind of processor.
//
// Next to the file stands the checksum it came with, so that a new version of
// this program gets the driver it needs. If that fails, or takes longer than
// wait, the old one has to do.
func FetchDriver(path, url, sum, member string, wait time.Duration) error {
	_, err := os.Stat(path)
	if err != nil {
		return fetchDriver(path, url, sum, member, wait)
	}
	if had, err := os.ReadFile(path + ".sum"); err == nil && string(had) != sum {
		if err := fetchDriver(path, url, sum, member, wait); err != nil {
			log.Printf("the driver %s stays as it is: %v", path, err)
		}
	}
	return nil
}

// Download gets a file whose checksum is known.
func Download(url, sum string, wait time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if got := sha256.Sum256(b); hex.EncodeToString(got[:]) != sum {
		return nil, fmt.Errorf("the file from %s is not the expected one (%s)", url, r.Status)
	}
	return b, nil
}

func fetchDriver(path, url, sum, member string, wait time.Duration) error {
	b, err := Download(url, sum, wait)
	if err != nil {
		return err
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return err
	}
	f, err := z.Open(fmt.Sprintf(member, runtime.GOARCH))
	if err != nil {
		return err
	}
	defer f.Close()
	if b, err = io.ReadAll(f); err != nil {
		return err
	}
	// Or a power cut could leave half of it for good. Several services may do this
	// at once, each with a file of its own.
	next := fmt.Sprintf("%s.new%d", path, os.Getpid())
	if err := os.WriteFile(next, b, 0o644); err != nil {
		return err
	}
	defer os.Remove(next)
	old := path + ".old"
	os.Remove(old)
	if err := os.Rename(next, path); err != nil {
		// The old one is in use. Windows lets it be renamed, but not replaced.
		if err := os.Rename(path, old); err != nil {
			return err
		}
		if err := os.Rename(next, path); err != nil {
			return errors.Join(err, os.Rename(old, path))
		}
	}
	return os.WriteFile(path+".sum", []byte(sum), 0o644)
}

// OpenAdapter connects this process to the adapter.
func OpenAdapter() (io.ReadWriteCloser, error) {
	wait := 3 * time.Second
	c, err := winio.DialPipe(pipeName, &wait)
	if err != nil {
		return nil, err
	}
	return newFrames(c), nil
}

// RunService holds the adapter until Windows stops the service.
func RunService() error { return svc.Run(serviceName, handler{}) }

type handler struct{}

func (handler) Execute(_ []string, req <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	st <- svc.Status{State: svc.StartPending, WaitHint: 30000}
	stop, done := make(chan struct{}), make(chan error, 1)
	go func() { done <- hold(stop) }()
	st <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case err := <-done:
			return err != nil, 1
		case r := <-req:
			switch r.Cmd {
			case svc.Interrogate:
				st <- r.CurrentStatus
			case svc.Stop, svc.Shutdown:
				st <- svc.Status{State: svc.StopPending, WaitHint: 10000}
				close(stop)
				<-done
				return false, 0
			}
		}
	}
}

// adapterID stays the same, so that Windows recognizes the adapter.
var adapterID = windows.GUID{Data1: 0x6f1d4a52, Data2: 0x90c3, Data3: 0x4b7e, Data4: [8]byte{0xa1, 0x5c, 0x2e, 0x77, 0x0b, 0x93, 0xd8, 0x46}}

// hold keeps the adapters of the plan until stop or until one of them fails.
func hold(stop <-chan struct{}) error {
	a, err := readApplied()
	if err != nil {
		return err
	}
	if err := a.Plan.Check(); err != nil {
		return err
	}
	earlier := !HomeWorks && a.Plan.Home != nil
	if earlier {
		a.Plan.Home = nil
	}
	to := map[string][]string{}
	for _, f := range a.Plan.Forward {
		to[f] = []string{Device}
	}
	if h := a.Plan.Home; h != nil {
		if err := retry(func() error { return guardHome(h) }); err != nil {
			return err
		}
		to[h.Iface] = append(to[h.Iface], ProgramsDevice)
	}
	fw, err := newForwarder(to, a.Plan.Home)
	if err != nil {
		return err
	}
	defer fw.close()
	if earlier { // now that the forwarding of an earlier version is off
		go retry(func() error { return guardHome(nil) })
	}
	var parts []func(applied, *forwarder, <-chan struct{}) error
	if a.Plan.Addr != "" {
		parts = append(parts, holdNetworks)
	}
	if a.Plan.steers() {
		parts = append(parts, holdPrograms)
	}
	if len(a.Plan.Programs) == 0 { // nobody else would free a program whose rule is gone
		go retry(func() error { return steer.Guard(nil) })
	}
	end, done := make(chan struct{}), make(chan error, len(parts))
	for _, f := range parts {
		go func() { done <- f(a, fw, end) }()
	}
	left := len(parts)
	select {
	case err = <-done:
		left--
	case <-stop:
	}
	close(end)
	for range left {
		err = errors.Join(err, <-done)
	}
	return err
}

// steers reports whether the plan needs the adapter for programs.
func (p Plan) steers() bool { return len(p.Programs) > 0 || HomeWorks && p.Home != nil }

func holdNetworks(a applied, fw *forwarder, stop <-chan struct{}) error {
	ad, err := wintun.CreateAdapter(Device, "Network_Mesh", &adapterID)
	if err != nil {
		return err
	}
	defer ad.Close()
	removeRules() // of a service that did not end properly
	setHosts(nil)
	luid := winipcfg.LUID(ad.LUID())
	addr, err := netip.ParsePrefix(a.Plan.Addr)
	if err != nil {
		return err
	}
	if err := luid.SetIPAddressesForFamily(windows.AF_INET, []netip.Prefix{addr}); err != nil {
		return err
	}
	if err := retry(func() error { return setInterface(luid, len(a.Plan.Forward) > 0) }); err != nil {
		return err
	}
	fw.sync()
	session, err := ad.StartSession(1 << 22)
	if err != nil {
		return err
	}
	defer session.End()

	// Only the user's account and that of the app's own service.
	ln, err := winio.ListenPipe(pipeName, &winio.PipeConfig{
		SecurityDescriptor: fmt.Sprintf("D:P(A;;GA;;;SY)(A;;GRGW;;;%s)(A;;GRGW;;;%s)", a.SID, appService),
		InputBufferSize:    1 << 17, OutputBufferSize: 1 << 17,
	})
	if err != nil {
		return err
	}
	allowed := []netip.Prefix{addr.Masked()}
	var routes []netip.Prefix
	for _, r := range a.Plan.Routes {
		p, err := netip.ParsePrefix(r)
		if err != nil {
			return err
		}
		routes = append(routes, p)
	}
	h := &hub{session: session, allowed: append(allowed, routes...)}
	quit := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() { h.fromSystem(quit) })
	wg.Go(func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			h.serve(c, luid, routes, a.Plan)
		}
	})
	for tick := time.NewTicker(3 * time.Second); ; {
		select {
		case <-tick.C:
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

func retry(f func() error) (err error) {
	for range 20 {
		if err = f(); err == nil {
			return nil
		}
		time.Sleep(200 * time.Millisecond) // a new interface takes a moment
	}
	return err
}

func setInterface(luid winipcfg.LUID, forwarding bool) error {
	row, err := luid.IPInterface(windows.AF_INET)
	if err != nil {
		return err
	}
	row.NLMTU = mtu
	row.ForwardingEnabled = forwarding
	row.UseAutomaticMetric = false
	row.Metric = 5
	row.SitePrefixLength = 0 // Windows refuses its own value
	return row.Set()
}

func setForwarding(luid winipcfg.LUID, on bool) error {
	row, err := luid.IPInterface(windows.AF_INET)
	if err != nil {
		return err
	}
	row.ForwardingEnabled = on
	row.SitePrefixLength = 0
	return row.Set()
}

func adapter(name string) (luid winipcfg.LUID, index uint32, ok bool) {
	i, err := net.InterfaceByName(name)
	if err != nil {
		return 0, 0, false // down now
	}
	luid, err = winipcfg.LUIDFromIndex(uint32(i.Index))
	return luid, uint32(i.Index), err == nil
}

// forwarder lets devices of other networks reach our adapters, and nothing else
// through this computer. Windows passes packets from an adapter that forwards
// on to every other one, so a filter refuses the rest.
type forwarder struct {
	to   map[string][]string // which of our adapters each one may reach
	home *Home

	mu      sync.Mutex
	how     string // the devices at home go on: HomeApp, HomeRouter or nothing
	filter  *wf.Session
	changed map[winipcfg.LUID]forwarding
	on      map[string]bool // adapters whose forwarding is ours
}

type forwarding struct {
	name  string
	index uint32
	ways  string // changes when our adapters do
	rules []wf.RuleID
}

func newForwarder(to map[string][]string, home *Home) (*forwarder, error) {
	resetForwarding()
	f := &forwarder{to: to, home: home, changed: map[winipcfg.LUID]forwarding{}, on: map[string]bool{}}
	if len(to) == 0 {
		return f, nil
	}
	// The filters go away together with this process.
	err := retry(func() (err error) {
		f.filter, err = wf.New(&wf.Options{Name: "Network_Mesh", Dynamic: true})
		return err
	})
	return f, err
}

func (f *forwarder) drop(rules []wf.RuleID) {
	for _, id := range rules {
		f.filter.DeleteRule(id)
	}
}

// sync sets up the adapters that are there now. A VPN gets a new adapter each
// time it connects, often with the same LUID.
func (f *forwarder) sync() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for luid, c := range f.changed {
		// The next adapter may get the index of one that is gone.
		if _, index, ok := adapter(c.name); !ok || index != c.index {
			f.drop(c.rules)
			delete(f.changed, luid)
		}
	}
	for n, to := range f.to {
		luid, index, ok := adapter(n)
		if !ok {
			continue
		}
		row, err := luid.IPInterface(windows.AF_INET)
		if err != nil {
			continue
		}
		home := f.home != nil && f.home.Iface == n
		old, ours := f.changed[luid]
		if home && f.how == "" && len(to) == 1 { // only for them
			// First the rules: something else may have forwarding on, or it may not
			// turn off, and then guardHome alone keeps the devices in.
			f.drop(old.rules)
			delete(f.changed, luid)
			if f.on[n] && (!row.ForwardingEnabled || setForwarding(luid, false) == nil) {
				f.forget(n)
			}
			continue
		}
		if !ours && row.ForwardingEnabled && !home {
			continue // the computer already routes for this network
		}
		var ends []uint32
		var programs uint32
		for _, d := range to {
			if _, i, ok := adapter(d); ok {
				ends = append(ends, i)
				if d == ProgramsDevice {
					programs = i
				}
			}
		}
		if home && f.how == HomeRouter {
			ends = append(ends, index)
		}
		if ways := fmt.Sprint(ends); !ours || old.ways != ways {
			if home && ours {
				// The old ones may let the devices past the VPN, so they go even if the
				// new ones fail.
				f.drop(old.rules)
				old.rules = nil
				delete(f.changed, luid)
			}
			// What the computer lets through without us stays as it is.
			rules, err := f.allow(index, ends, programs, home, f.on[n] || !row.ForwardingEnabled)
			if err != nil {
				f.drop(rules)
				if home && f.on[n] {
					setForwarding(luid, false)
				}
				continue
			}
			f.drop(old.rules)
			f.changed[luid] = forwarding{n, index, ways, rules}
		}
		if !row.ForwardingEnabled {
			if !f.on[n] {
				f.remember(n)
			}
			setForwarding(luid, true) // if this fails, the next sync tries again
		}
	}
}

// lead says how the devices at home go on from now.
func (f *forwarder) lead(how string) {
	f.mu.Lock()
	changed := f.how != how
	f.how = how
	f.mu.Unlock()
	if changed {
		f.sync()
	}
}

// allow lets packets from an adapter go to some of ours, and refuses all others
// if only is set. From the network at home, only its own devices reach the
// programs' adapter.
func (f *forwarder) allow(index uint32, ends []uint32, programs uint32, home, only bool) (added []wf.RuleID, err error) {
	add := func(r wf.Rule) error {
		id, err := windows.GenerateGUID()
		if err != nil {
			return err
		}
		r.ID, r.Name, r.Layer = wf.RuleID(id), "Network_Mesh: only bridges", wf.LayerIPForwardV4
		if err := f.filter.AddRule(&r); err != nil {
			return err
		}
		added = append(added, r.ID)
		return nil
	}
	from := same(wf.FieldSourceInterfaceIndex, index)
	way := func(to uint32) []*wf.Match {
		m := []*wf.Match{from, same(wf.FieldDestinationInterfaceIndex, to)}
		if home && (to == programs || to == index) {
			m = append(m, same(wf.FieldIPSourceAddress, netip.MustParsePrefix(f.home.Prefix)))
		}
		return m
	}
	if home { // past guardHome
		for _, e := range ends {
			if err := add(wf.Rule{Sublayer: homeLayer, Weight: 9, Action: wf.ActionPermit, Conditions: way(e)}); err != nil {
				return added, err
			}
		}
	}
	if !only {
		return added, nil
	}
	for _, e := range ends {
		if err := add(wf.Rule{Weight: 15, Action: wf.ActionPermit, Conditions: way(e)}); err != nil {
			return added, err
		}
	}
	return added, add(wf.Rule{Weight: 14, Action: wf.ActionBlock, HardAction: true, Conditions: []*wf.Match{from}})
}

// remember writes down that an adapter did not pass packets on before.
func (f *forwarder) remember(name string) {
	f.on[name] = true
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, planKey, registry.QUERY_VALUE|registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return
	}
	defer k.Close()
	if names, _, _ := k.GetStringsValue(forwardValue); !slices.Contains(names, name) {
		k.SetStringsValue(forwardValue, append(names, name))
	}
}

// forget: from now on, somebody else who turns forwarding on keeps it.
func (f *forwarder) forget(name string) {
	delete(f.on, name)
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, planKey, registry.QUERY_VALUE|registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return
	}
	defer k.Close()
	names, _, _ := k.GetStringsValue(forwardValue)
	k.SetStringsValue(forwardValue, slices.DeleteFunc(names, func(n string) bool { return n == name }))
}

func (f *forwarder) close() {
	resetForwarding()
	if f.filter != nil {
		f.filter.Close()
	}
}

// forwardedByUs lists the adapters whose forwarding a forwarder has turned on.
func forwardedByUs() []string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, planKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return nil
	}
	defer k.Close()
	list, _, _ := k.GetStringsValue(forwardValue)
	return list
}

// resetForwarding turns off what a forwarder has turned on.
func resetForwarding() {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, planKey, registry.QUERY_VALUE|registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return
	}
	defer k.Close()
	list, _, _ := k.GetStringsValue(forwardValue)
	for _, n := range list {
		if luid, _, ok := adapter(n); ok {
			setForwarding(luid, false)
		}
	}
	k.DeleteValue(forwardValue)
}

// hub passes packets between the adapter and the app.
type hub struct {
	session wintun.Session
	allowed []netip.Prefix // where packets of the app may claim to come from

	mu     sync.Mutex
	client *frames
}

func (h *hub) drop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.client != nil {
		h.client.Close()
	}
}

// fromSystem passes on what programs send to the adapter.
func (h *hub) fromSystem(quit <-chan struct{}) {
	for {
		select {
		case <-quit:
			return
		default:
		}
		p, err := h.session.ReceivePacket()
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			windows.WaitForSingleObject(h.session.ReadWaitEvent(), 250)
			continue
		}
		if err != nil {
			return
		}
		h.mu.Lock()
		c := h.client
		h.mu.Unlock()
		if c != nil {
			c.Write(p)
		}
		h.session.ReleaseReceivePacket(p)
	}
}

// serve handles the app until it goes away. The routes exist only meanwhile,
// so that a closed app does not swallow the traffic.
func (h *hub) serve(c net.Conn, luid winipcfg.LUID, routes []netip.Prefix, plan Plan) {
	f := newFrames(c)
	h.mu.Lock()
	h.client = f
	h.mu.Unlock()
	for _, r := range routes {
		luid.AddRoute(r, netip.IPv4Unspecified(), 0)
	}
	orders := make(chan []byte, 4)
	var obeyed sync.WaitGroup
	obeyed.Go(func() { obey(orders, luid, plan) })
	buf := make([]byte, 0xffff)
	for {
		n, err := f.Read(buf)
		if err != nil {
			break
		}
		if n > 1 && buf[0] == orderMark {
			select {
			case orders <- bytes.Clone(buf[1:n]):
			default: // the app tells it again
			}
			continue
		}
		if n < 20 || n > mtu || buf[0]>>4 != 4 {
			continue
		}
		src := netip.AddrFrom4([4]byte(buf[12:16]))
		if !slices.ContainsFunc(h.allowed, func(p netip.Prefix) bool { return p.Contains(src) }) {
			continue
		}
		if p, err := h.session.AllocateSendPacket(n); err == nil { // else it is full
			copy(p, buf[:n])
			h.session.SendPacket(p)
		}
	}
	close(orders)
	obeyed.Wait()
	setHosts(nil)
	setNames(luid, Plan{})
	f.Close()
	h.mu.Lock()
	h.client = nil
	h.mu.Unlock()
	for _, r := range routes {
		luid.DeleteRoute(r, netip.IPv4Unspecified())
	}
}

// Windows sends questions about some names to a particular server if a rule in
// its Name Resolution Policy Table says so. Rules that an organization sets
// make Windows ignore all others, so ours then go beside them.
const (
	rulesLocal  = `SYSTEM\CurrentControlSet\Services\Dnscache\Parameters\DnsPolicyConfig`
	rulesPolicy = `SOFTWARE\Policies\Microsoft\Windows NT\DNSClient\DnsPolicyConfig`
	ruleID      = `{6f1d4a52-90c3-4b7e-a15c-2e770b93d8%02x}`
	maxRules    = 256 // that ruleID has room for
)

func removeRules() (policy bool) {
	for _, base := range []string{rulesLocal, rulesPolicy} {
		for i := range maxRules {
			if registry.DeleteKey(registry.LOCAL_MACHINE, base+`\`+fmt.Sprintf(ruleID, i)) != nil {
				break
			}
			policy = policy || base == rulesPolicy
		}
	}
	return dropEmptyPolicy() || policy
}

// setNames sends the domains of the plan to its name server, except those that
// another program has rules for: when two rules share a name, Windows drops one
// of them with all of its names. Tailscale's own program has one for ts.net. It
// returns the names of the others.
func setNames(luid winipcfg.LUID, p Plan) (others []string) {
	policy := removeRules()
	bases := []string{rulesLocal}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, rulesPolicy, registry.READ); err == nil {
		if names, err := k.ReadSubKeyNames(0); err == nil && len(names) > 0 {
			bases = append(bases, rulesPolicy)
		}
		k.Close()
	}
	others = othersNames()
	names := freeNames(p.Domains, others)
	for i, group := range ruleGroups(names) {
		for _, base := range bases {
			k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, base+`\`+fmt.Sprintf(ruleID, i), registry.SET_VALUE)
			if err != nil {
				continue
			}
			k.SetDWordValue("Version", 1)
			k.SetStringsValue("Name", group)
			k.SetStringValue("GenericDNSServers", p.DNS)
			k.SetDWordValue("ConfigOptions", 8) // use GenericDNSServers
			k.Close()
		}
	}
	var search []string
	if p.Short != "" {
		search = []string{p.Short}
	}
	// This also makes Windows read the rules again.
	luid.SetDNS(windows.AF_INET, nil, search)
	if policy || len(bases) > 1 {
		gp.NotifyMachinePolicyChange()
	}
	rereadNames()
	FlushNames()
	return others
}

// Routes lists the networks that the system can reach, without default routes.
func Routes() (out []SysRoute) {
	table, err := winipcfg.GetIPForwardTable2(windows.AF_INET)
	if err != nil {
		return nil
	}
	for i := range table {
		p := table[i].DestinationPrefix.Prefix()
		ifc, err := net.InterfaceByIndex(int(table[i].InterfaceIndex))
		if err != nil || !p.IsValid() || p.Bits() == 0 || p.Addr().IsMulticast() || p.Addr().IsLoopback() || p.Addr() == netip.AddrFrom4([4]byte{255, 255, 255, 255}) || Ours(ifc.Name) {
			continue
		}
		out = append(out, SysRoute{ifc.Name, p.Masked()})
	}
	return out
}

// Defaults lists the adapters that a default route leads to.
func Defaults() (out []string) {
	table, err := winipcfg.GetIPForwardTable2(windows.AF_INET)
	if err != nil {
		return nil
	}
	for i := range table {
		if p := table[i].DestinationPrefix.Prefix(); p.IsValid() && p.Bits() == 0 {
			if ifc, err := net.InterfaceByIndex(int(table[i].InterfaceIndex)); err == nil && !Ours(ifc.Name) && table[i].Metric < lastResort {
				out = append(out, ifc.Name)
			}
		}
	}
	return out
}

// Upstreams are the name servers of the computer for all other names.
func Upstreams() []netip.Addr { return nameServers(func(name string) bool { return !Ours(name) }) }

// DNSOf lists the name servers that belong to an adapter.
func DNSOf(iface string) []netip.Addr {
	return nameServers(func(name string) bool { return name == iface })
}

func nameServers(of func(iface string) bool) (out []netip.Addr) {
	list, err := winipcfg.GetAdaptersAddresses(windows.AF_UNSPEC, winipcfg.GAAFlagIncludeGateways)
	if err != nil {
		return nil
	}
	for _, a := range list {
		if a.OperStatus != winipcfg.IfOperStatusUp || !of(a.FriendlyName()) {
			continue
		}
		for d := a.FirstDNSServerAddress; d != nil; d = d.Next {
			ip, ok := netip.AddrFromSlice(d.Address.IP())
			// Windows lists these placeholders where nothing is set.
			if ip = ip.Unmap(); ok && !strings.HasPrefix(ip.String(), "fec0:") && !slices.Contains(out, ip) {
				out = append(out, ip)
			}
		}
	}
	return out
}

// Reapply is not needed: the service sets everything up when it starts.
func Reapply() error { return errors.New("not used on this system") }

// Helper is for systems that can pass the plan as input.
func Helper(io.Reader) error { return errors.New("not used on this system") }
