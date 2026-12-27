package lock

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/tailscale/wf"
	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"

	"network-mesh/internal/netsetup"
	"network-mesh/internal/vpn"
)

// The filters stay in Windows whatever becomes of the service. It only keeps
// them up to date: a VPN gets a new adapter, or its server another address.

const (
	serviceName = "NetworkMeshLock"
	// Everybody can read this key, and only administrators can write it.
	stateKey = `SOFTWARE\Network_Mesh`
	// Only administrators can read this one.
	knownKey   = stateKey + `\LockServers`
	knownValue = "Known"
	savedValue = "Lock"
	openValue  = "LockOpen"
	errorValue = "LockError"
	readyValue = "LockReady" // the filters are in force
)

var (
	provider = wf.ProviderID{Data1: 0x3c0f7a86, Data2: 0x52be, Data3: 0x4e0a, Data4: [8]byte{0x8b, 0x31, 0xd4, 0x6e, 0x90, 0x1f, 0x25, 0xc7}}
	sublayer = wf.SublayerID{Data1: 0x3c0f7a86, Data2: 0x52be, Data3: 0x4e0a, Data4: [8]byte{0x8b, 0x31, 0xd4, 0x6e, 0x90, 0x1f, 0x25, 0xc8}}
)

func key(access uint32) (registry.Key, error) {
	return registry.OpenKey(registry.LOCAL_MACHINE, stateKey, access|registry.WOW64_64KEY)
}

func text(name string) string {
	k, err := key(registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	s, _, _ := k.GetStringValue(name)
	return s
}

// put writes a value, or deletes it if it is empty.
func put(name, value string) error {
	if text(name) == value {
		return nil
	}
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, stateKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	if value == "" {
		if err := k.DeleteValue(name); !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	return k.SetStringValue(name, value)
}

func load() (s saved, err error) {
	b := text(savedValue)
	if b == "" {
		return s, os.ErrNotExist
	}
	if err := json.Unmarshal([]byte(b), &s); err != nil {
		return s, err
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, knownKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return s, nil // not looked for yet
	}
	if err != nil {
		return s, err
	}
	defer k.Close()
	if b, _, err = k.GetStringValue(knownValue); err != nil {
		return s, err
	}
	return s, json.Unmarshal([]byte(b), &s.Known)
}

func store(s saved) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	list, err := json.Marshal(s.Known)
	if err != nil {
		return err
	}
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, knownKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	sd, err := windows.SecurityDescriptorFromString("D:P(A;CI;KA;;;SY)(A;CI;KA;;;BA)")
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if err := windows.SetNamedSecurityInfo(`MACHINE\`+knownKey, windows.SE_REGISTRY_KEY, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		return err
	}
	return errors.Join(k.SetStringValue(knownValue, string(list)), put(savedValue, string(b)))
}

func openUntil() time.Time {
	n, err := strconv.ParseInt(text(openValue), 10, 64)
	return within(time.Unix(n, 0), err)
}

// Get reads the state. Everybody may.
func Get() State {
	s := State{Supported: true, VPNs: []string{}}
	b := text(savedValue)
	if b == "" {
		return s
	}
	s.On = true
	var x saved
	if json.Unmarshal([]byte(b), &x) != nil || len(x.VPNs) == 0 {
		s.Error = Damaged
		return s
	}
	s.VPNs, s.Changed, s.Error = x.VPNs, x.others(), text(errorValue)
	if s.Error == "" && !running() {
		s.Error = Stopped
	}
	if t := openUntil(); !t.IsZero() {
		s.Open = t.Unix()
	}
	return s
}

// running asks for no more rights than every user has.
func running() bool {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(m)
	name, _ := windows.UTF16PtrFromString(serviceName)
	h, err := windows.OpenService(m, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(h)
	var st windows.SERVICE_STATUS
	return windows.QueryServiceStatus(h, &st) == nil && (st.CurrentState == windows.SERVICE_RUNNING || st.CurrentState == windows.SERVICE_START_PENDING)
}

func protected(exe string) bool {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	return err == nil && strings.HasPrefix(strings.ToLower(filepath.Clean(exe)), strings.ToLower(dir)+`\`)
}

func install(s saved) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if !protected(exe) {
		return netsetup.ErrNotInstalled
	}
	was, had := load()
	if had != nil {
		// Later there may be no way to get it: a first WireGuard network could
		// not be added while the internet is closed. Without it, everything but
		// WireGuard still works.
		got := make(chan error, 1)
		go func() { got <- vpn.FetchDriver(exe) }()
		select {
		case err := <-got:
			if err != nil {
				log.Print(err)
			}
		case <-time.After(20 * time.Second): // the internet is still open
			log.Print("the driver of WireGuard takes too long")
		}
	}
	if err := start(exe, s); err != nil {
		if had == nil { // the choice of before still holds
			return errors.Join(err, start(exe, was))
		}
		return errors.Join(err, remove())
	}
	return nil
}

func start(exe string, s saved) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	if err := stop(m); err != nil {
		return err
	}
	if err := errors.Join(put(openValue, ""), put(errorValue, ""), put(readyValue, ""), store(s)); err != nil {
		return err
	}
	x, err := m.CreateService(serviceName, exe, mgr.Config{
		DisplayName: "Network_Mesh protection",
		Description: "Closes the internet for the whole computer while the chosen VPN is off",
		StartType:   mgr.StartAutomatic,
	}, "lockservice")
	if err != nil {
		return err
	}
	defer x.Close()
	if err := errors.Join(x.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 2 * time.Second}}, 86400), x.SetRecoveryActionsOnNonCrashFailures(true)); err != nil {
		return err
	}
	if err := x.Start(); err != nil {
		return err
	}
	// Only the service can read what belongs to WireGuard.
	for range 120 {
		time.Sleep(250 * time.Millisecond)
		if text(readyValue) != "" {
			return nil
		}
		if e := text(errorValue); e != "" {
			return errors.New(e)
		}
	}
	return windows.ERROR_TIMEOUT
}

// stop ends the service and deletes it. An error means that it may still run,
// and then it would close the internet again.
func stop(m *mgr.Mgr) error {
	s, err := m.OpenService(serviceName)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	}
	if err != nil {
		return err
	}
	// Windows must not start it again.
	s.ResetRecoveryActions()
	s.Control(svc.Stop)
	st, err := s.Query()
	for range 40 {
		if err != nil || st.State == svc.Stopped {
			break
		}
		time.Sleep(250 * time.Millisecond)
		st, err = s.Query()
	}
	if err == nil && st.State != svc.Stopped && st.ProcessId != 0 {
		err = kill(st.ProcessId)
	}
	if err != nil {
		s.Close()
		return fmt.Errorf("the service does not stop: %w", err)
	}
	err = s.Delete()
	s.Close()
	for range 40 { // it is gone once the last handle is closed
		s, oerr := m.OpenService(serviceName)
		if oerr != nil {
			break
		}
		s.Close()
		time.Sleep(100 * time.Millisecond)
	}
	if errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
		return nil
	}
	return err
}

// kill stops the process of the service, which has not done so itself.
func kill(pid uint32) error {
	p, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return nil // it is gone
	}
	if err != nil {
		return err
	}
	defer windows.CloseHandle(p)
	terr := windows.TerminateProcess(p, 1)
	if e, err := windows.WaitForSingleObject(p, 5000); err != nil || e != windows.WAIT_OBJECT_0 {
		return errors.Join(terr, err, windows.ERROR_TIMEOUT)
	}
	return nil
}

// remove frees the computer. The choice goes last: while anything of it may
// still be in force, the window has to say so.
func remove() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	if err := stop(m); err != nil {
		return err
	}
	if _, err := filter(nil); err != nil {
		put(errorValue, err.Error())
		return err
	}
	netsetup.SetServers(nil)
	netsetup.FlushNames()
	if err := registry.DeleteKey(registry.LOCAL_MACHINE, knownKey); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	for _, v := range []string{openValue, errorValue, readyValue, savedValue} {
		if err := put(v, ""); err != nil {
			return err
		}
	}
	return nil
}

func open(until time.Time) error {
	if _, err := load(); err != nil {
		return err
	}
	if until.IsZero() {
		return put(openValue, "")
	}
	return put(openValue, fmt.Sprint(until.Unix())) // the service sees it at once
}

// rule is one filter in all layers that it makes sense in.
type rule struct {
	name   string
	weight uint64
	action wf.Action
	v4, v6 bool
	// passing means what others send through this computer.
	own, passing []*wf.Match
	// no layer of the kind if its matches are nil and this is not set
	allOwn, allPassing bool
}

func is(f wf.FieldID, v any) *wf.Match {
	return &wf.Match{Field: f, Op: wf.MatchTypeEqual, Value: v}
}

// plan makes the filters.
func plan(s saved, luids []uint64, exe string) (out []rule, err error) {
	self4, self6 := netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")
	out = append(out,
		rule{name: "this computer", weight: 9, action: wf.ActionPermit, v4: true, own: []*wf.Match{is(wf.FieldIPRemoteAddress, self4)}},
		rule{name: "this computer", weight: 9, action: wf.ActionPermit, v6: true, own: []*wf.Match{is(wf.FieldIPRemoteAddress, self6)}},
		// It may talk to itself by its other addresses too.
		rule{name: "this computer", weight: 9, action: wf.ActionPermit, v4: true, v6: true,
			own: []*wf.Match{{Field: wf.FieldFlags, Op: wf.MatchTypeFlagsAllSet, Value: wf.ConditionFlagIsLoopback}}})
	for _, l := range luids {
		out = append(out, rule{name: "through a VPN", weight: 9, action: wf.ActionPermit, v4: true, v6: true,
			own: []*wf.Match{is(wf.FieldIPLocalInterface, l)}, passing: []*wf.Match{is(wf.FieldIPForwardInterface, l)}})
	}
	for _, d := range s.doors() {
		proto := wf.IPProtoUDP
		if d.proto == "tcp" {
			proto = wf.IPProtoTCP
		}
		for ips := range slices.Chunk(d.ips, 64) {
			r := rule{name: "the server of a VPN", weight: 8, action: wf.ActionPermit, v4: !d.v6, v6: d.v6,
				own: []*wf.Match{is(wf.FieldIPProtocol, proto), is(wf.FieldIPRemotePort, d.port)}}
			for _, ip := range ips {
				r.own = append(r.own, is(wf.FieldIPRemoteAddress, ip))
			}
			out = append(out, r)
		}
	}
	id, err := wf.AppID(exe)
	if err != nil {
		return nil, err
	}
	out = append(out,
		rule{name: "names of the servers", weight: 7, action: wf.ActionPermit, v4: true, v6: true, own: []*wf.Match{
			is(wf.FieldALEAppID, strings.ToLower(id)), is(wf.FieldIPProtocol, wf.IPProtoUDP), is(wf.FieldIPRemotePort, uint16(53)),
			{Field: wf.FieldIPLocalPort, Op: wf.MatchTypeRange, Value: wf.Range{From: askPorts[0], To: askPorts[1]}}}},
		// The names of sites tell a lot, so the router must not hear them either.
		rule{name: "names of sites", weight: 6, action: wf.ActionBlock, v4: true, v6: true, own: []*wf.Match{
			is(wf.FieldIPProtocol, wf.IPProtoUDP), is(wf.FieldIPProtocol, wf.IPProtoTCP), is(wf.FieldIPRemotePort, uint16(53)), is(wf.FieldIPRemotePort, uint16(853))}})
	for i, l := range [][]string{homeV4, homeV6} {
		r := rule{name: "the home network", weight: 5, action: wf.ActionPermit, v4: i == 0, v6: i == 1}
		for _, p := range l {
			n := netip.MustParsePrefix(p)
			r.own = append(r.own, is(wf.FieldIPRemoteAddress, n))
			r.passing = append(r.passing, is(wf.FieldIPDestinationAddress, n))
		}
		out = append(out, r)
	}
	return append(out, rule{name: "nothing else", weight: 1, action: wf.ActionBlock, v4: true, v6: true, allOwn: true, allPassing: true}), nil
}

// starting are the rules for the moments before Windows has read the others.
// Its list does not show them, so they have IDs that are known.
func starting(rules []rule) (out []rule) {
	for _, r := range rules {
		if slices.Contains([]string{"this computer", "the home network", "nothing else"}, r.name) {
			out = append(out, r)
		}
	}
	return out
}

// The filters have IDs that are known, because Windows does not list all of
// them, and what others have in its list may be impossible to read. There are
// several sets: a new one is complete before the old one goes.
const (
	maxRules = 1024 // in one set
	sets     = 3
	startSet = sets // for the start of Windows
	maxStart = 64
)

func ruleID(set, i int) wf.RuleID {
	return wf.RuleID{Data1: 0x3c100000 + uint32(set)<<12 + uint32(i), Data2: 0x52be, Data3: 0x4e0a, Data4: provider.Data4}
}

const (
	notFound = syscall.Errno(windows.FWP_E_FILTER_NOT_FOUND)
	exists   = syscall.Errno(windows.FWP_E_ALREADY_EXISTS)
)

// kind is how long a filter stays.
type kind int

const (
	forNow kind = iota // until its session ends
	forGood
	atStart
)

// build makes the filters for all layers. They have no IDs yet.
func build(rules []rule, k kind) (out []*wf.Rule) {
	for _, r := range rules {
		put := func(l wf.LayerID, m []*wf.Match) {
			x := &wf.Rule{Name: "Network_Mesh protection: " + r.name, Layer: l, Sublayer: sublayer, Weight: r.weight,
				Action: r.action, Conditions: m, Persistent: k == forGood, BootTime: k == atStart}
			if k != forNow {
				x.Provider = provider
			}
			out = append(out, x)
		}
		for _, f := range []struct {
			on            bool
			out, in, pass wf.LayerID
		}{{r.v4, wf.LayerALEAuthConnectV4, wf.LayerALEAuthRecvAcceptV4, wf.LayerIPForwardV4}, {r.v6, wf.LayerALEAuthConnectV6, wf.LayerALEAuthRecvAcceptV6, wf.LayerIPForwardV6}} {
			if !f.on {
				continue
			}
			if r.own != nil || r.allOwn {
				put(f.out, r.own)
				put(f.in, r.own)
			}
			if r.passing != nil || r.allPassing {
				put(f.pass, r.passing)
			}
		}
	}
	return out
}

// add gives a filter its place. there means that the place is taken.
func add(s *wf.Session, r *wf.Rule, set, i int) (there bool, err error) {
	r.ID = ruleID(set, i)
	if err = s.AddRule(r); errors.Is(err, exists) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", r.Name, err)
	}
	return false, nil
}

// wipe deletes a set, its first filter last: that one says that the set is in
// use. It goes on after an error.
func wipe(s *wf.Session, set, n int) error {
	var errs error
	for i := n - 1; i >= 0; i-- {
		if err := s.DeleteRule(ruleID(set, i)); err != nil && !errors.Is(err, notFound) {
			errs = err
		}
	}
	return errs
}

// filter replaces all filters and returns the set that is now in force, or -1.
// An error with a set means that old ones are left. Without rules, nothing is
// left in Windows.
func filter(rules []rule) (set int, err error) {
	s, err := wf.New(&wf.Options{Name: "Network_Mesh"})
	if err != nil {
		return -1, err
	}
	defer s.Close()
	if len(rules) == 0 {
		errs := wipe(s, startSet, maxStart)
		for i := range sets {
			errs = errors.Join(errs, wipe(s, i, maxRules))
		}
		if errs == nil {
			s.DeleteSublayer(sublayer)
			s.DeleteProvider(provider)
		}
		return -1, errs
	}
	s.AddProvider(&wf.Provider{ID: provider, Name: "Network_Mesh", Persistent: true}) // may be there
	s.AddSublayer(&wf.Sublayer{ID: sublayer, Name: "Network_Mesh: no internet without a VPN", Provider: provider, Persistent: true, Weight: 0xffe0})
	list := build(rules, forGood)
	if len(list) > maxRules {
		return -1, errors.New("too many servers")
	}
	for set = 0; set < sets; set++ {
		there, err := add(s, list[0], set, 0)
		if err != nil {
			return -1, err
		}
		if !there {
			break
		}
	}
	if set == sets {
		return -1, errors.New("the filters of before cannot be deleted")
	}
	for i, r := range list {
		if i == 0 {
			continue
		}
		if _, err := add(s, r, set, i); err != nil {
			return -1, errors.Join(err, wipe(s, set, maxRules))
		}
	}
	return set, errors.Join(others(s, set), begin(s, rules))
}

// others deletes all sets but one.
func others(s *wf.Session, but int) (errs error) {
	for i := range sets {
		if i != but {
			errs = errors.Join(errs, wipe(s, i, maxRules))
		}
	}
	return errs
}

// begin sets the filters for the start of Windows.
func begin(s *wf.Session, rules []rule) error {
	errs := wipe(s, startSet, maxStart)
	for i, r := range build(starting(rules), atStart) {
		if _, err := add(s, r, startSet, i); err != nil {
			errs = errors.Join(errs, fmt.Errorf("at the start of Windows: %w", err))
		}
	}
	return errs
}

// heal puts back what somebody has deleted.
func heal(rules []rule, set int) error {
	s, err := wf.New(&wf.Options{Name: "Network_Mesh"})
	if err != nil {
		return err
	}
	defer s.Close()
	for i, r := range build(rules, forGood) {
		if _, err := add(s, r, set, i); err != nil {
			return err
		}
	}
	for i, r := range build(starting(rules), atStart) {
		if _, err := add(s, r, startSet, i); err != nil {
			return err
		}
	}
	return nil
}

// opening lets everything through for as long as it is not closed. It ends with
// this process too.
func opening() (*wf.Session, error) {
	s, err := wf.New(&wf.Options{Name: "Network_Mesh", Dynamic: true})
	if err != nil {
		return nil, err
	}
	for _, r := range build([]rule{{name: "open for a while", weight: 15, action: wf.ActionPermit, v4: true, v6: true, allOwn: true, allPassing: true}}, forNow) {
		id, err := windows.GenerateGUID()
		if err == nil {
			r.ID = wf.RuleID(id)
			err = s.AddRule(r)
		}
		if err != nil {
			s.Close()
			return nil, err
		}
	}
	return s, nil
}

// luids finds the adapters of the chosen VPNs that are there now, and our own.
func (s saved) luids() (out []uint64) {
	openvpn := slices.ContainsFunc(s.VPNs, func(id string) bool { return strings.HasPrefix(id, "ovpn:") })
	list, _ := winipcfg.GetAdaptersAddresses(windows.AF_UNSPEC, winipcfg.GAAFlagIncludeAllInterfaces)
	for _, a := range list {
		d, name := a.Description(), a.FriendlyName()
		ok := slices.Contains(ownDevs, name) || strings.HasPrefix(d, "WireGuard") && slices.Contains(s.devs(), name)
		// Another OpenVPN does not get this far: its server is closed.
		for _, prefix := range []string{"TAP-Windows", "OpenVPN", "Wintun"} {
			ok = ok || openvpn && strings.HasPrefix(d, prefix)
		}
		if ok {
			out = append(out, uint64(a.LUID))
		}
	}
	slices.Sort(out)
	return out
}

// askPorts are those from which the service asks for the names of servers. The
// filters let nothing else ask past the VPN. The hosts file cannot help here:
// it has the answers of before.
var askPorts = [2]uint16{47853, 47860}

func ask(ctx context.Context, name string) (out []netip.Addr) {
	n, err := dnsmessage.NewName(name)
	if err != nil {
		return nil
	}
	list, _ := winipcfg.GetAdaptersAddresses(windows.AF_UNSPEC, winipcfg.GAAFlagIncludeGateways)
	var servers []netip.Addr
	for _, a := range list {
		if a.OperStatus != winipcfg.IfOperStatusUp || slices.Contains(ownDevs, a.FriendlyName()) {
			continue
		}
		for d := a.FirstDNSServerAddress; d != nil; d = d.Next {
			if ip, ok := netip.AddrFromSlice(d.Address.IP()); ok && !slices.Contains(servers, ip.Unmap()) && !strings.HasPrefix(ip.String(), "fec0:") {
				servers = append(servers, ip.Unmap())
			}
		}
	}
	for _, s := range servers {
		for _, kind := range []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA} {
			out = append(out, question(ctx, s, n, kind)...)
		}
		if len(out) > 0 || ctx.Err() != nil {
			break
		}
	}
	return out
}

func question(ctx context.Context, server netip.Addr, name dnsmessage.Name, kind dnsmessage.Type) (out []netip.Addr) {
	id := uint16(rand.Uint32())
	q := dnsmessage.Message{Header: dnsmessage.Header{ID: id, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: name, Type: kind, Class: dnsmessage.ClassINET}}}
	b, err := q.Pack()
	if err != nil {
		return nil
	}
	var c net.Conn
	for p := askPorts[0]; p <= askPorts[1]; p++ {
		d := net.Dialer{LocalAddr: &net.UDPAddr{Port: int(p)}}
		if c, err = d.DialContext(ctx, "udp", netip.AddrPortFrom(server, 53).String()); err == nil {
			break
		}
	}
	if err != nil {
		return nil
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(1500 * time.Millisecond))
	defer context.AfterFunc(ctx, func() { c.SetDeadline(time.Now()) })()
	if _, err := c.Write(b); err != nil {
		return nil
	}
	b = make([]byte, 4096)
	for {
		n, err := c.Read(b)
		if err != nil {
			return nil
		}
		var m dnsmessage.Message
		if m.Unpack(b[:n]) != nil || m.ID != id || !m.Response || len(m.Questions) != 1 || m.Questions[0].Type != kind || !strings.EqualFold(m.Questions[0].Name.String(), name.String()) {
			continue
		}
		for _, a := range m.Answers {
			switch r := a.Body.(type) {
			case *dnsmessage.AResource:
				out = append(out, netip.AddrFrom4(r.A))
			case *dnsmessage.AAAAResource:
				out = append(out, netip.AddrFrom16(r.AAAA))
			}
		}
		return out
	}
}

// RunService keeps the filters until Windows stops the service. They stay.
func RunService() error { return svc.Run(serviceName, keeper{}) }

type keeper struct{}

func (keeper) Execute(_ []string, req <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	st <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- keep(ctx) }()
	for {
		select {
		case err := <-done:
			return err != nil, 1
		case r := <-req:
			switch r.Cmd {
			case svc.Interrogate:
				st <- r.CurrentStatus
			case svc.Stop, svc.Shutdown:
				st <- svc.Status{State: svc.StopPending, WaitHint: 15000}
				cancel()
				<-done
				return false, 0
			}
		}
	}
}

// hosts are the addresses for the hosts file, or a VPN without one cannot
// connect. The newest come first.
func (s saved) hosts() map[string]string {
	out := map[string]string{}
	for _, k := range s.Known {
		for _, e := range k.Servers {
			if _, err := netip.ParseAddr(e.Host); err == nil || len(e.IPs) == 0 {
				continue
			}
			l := slices.Clone(e.IPs)
			slices.SortStableFunc(l, func(a, b seen) int { return cmp.Compare(b.At, a.At) })
			var ips []string
			for _, x := range l[:min(len(l), 8)] {
				ips = append(ips, x.IP.String())
			}
			out[strings.ToLower(e.Host)] = strings.Join(ips, " ")
		}
	}
	return out
}

// keep is the only one that changes anything, and never after ctx is done:
// somebody may have freed the computer then.
func keep(ctx context.Context) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	s, err := load()
	if err != nil {
		put(errorValue, err.Error())
		return err
	}
	type found struct {
		saved
		err error
	}
	var (
		answer          = make(chan found, 1)
		asking          bool
		looked, checked time.Time
		last            string // the rules in force
		set             = -1
		old             bool // some of before are left
		free            *wf.Session
		first           = text(readyValue) == ""
	)
	defer func() {
		if free != nil {
			free.Close()
		}
	}()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		if !asking && time.Since(looked) > 20*time.Second {
			asking = true
			go func() { // names may take long
				now, _, err := look(ctx, s, ask)
				answer <- found{now, err}
			}()
		}
		if !first {
			if want := !openUntil().IsZero(); want != (free != nil) {
				if want {
					if free, _ = opening(); free != nil {
						netsetup.FlushNames() // Windows remembers that no name was found
					}
				} else {
					free.Close()
					free = nil
				}
			}
			rules, err := plan(s, s.luids(), exe)
			if err == nil {
				now := ""
				for _, r := range rules {
					now += r.name
					for _, m := range slices.Concat(r.own, r.passing) {
						now += fmt.Sprintf(" %v", m)
					}
					now += "\n"
				}
				switch late := time.Since(checked) > 10*time.Second; {
				case now != last || late && old:
					var n int
					n, err = filter(rules)
					if n >= 0 {
						last, set, old = now, n, err != nil
					}
					checked = time.Now()
				case late: // somebody may have deleted them
					if err = heal(rules, set); err != nil {
						last = ""
					}
					checked = time.Now()
				}
			}
			if err != nil {
				put(errorValue, err.Error())
			} else if !old {
				put(errorValue, "")
				put(readyValue, "1")
			}
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return nil
		case f := <-answer:
			if ctx.Err() != nil {
				return nil
			}
			asking, looked = false, time.Now()
			if first && f.err != nil {
				put(errorValue, f.err.Error())
				return f.err
			}
			first = false
			if !f.saved.equal(s) {
				s = f.saved
				if err := store(s); err != nil {
					put(errorValue, err.Error())
				}
			}
			netsetup.SetServers(s.hosts())
		}
	}
}

// Reapply is for systems where an update has to renew the rules.
func Reapply() error { return nil }
