package lock

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tailscale/wf"
	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"

	"network-mesh/internal/netsetup"
)

// The filters stay in Windows whatever becomes of the service. It only keeps
// them up to date: a VPN gets a new adapter, or its server another address.

const (
	serviceName = "NetworkMeshLock"
	// Everybody can read this key, and only administrators can write it.
	stateKey   = `SOFTWARE\Network_Mesh`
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
	return s, json.Unmarshal([]byte(b), &s)
}

func store(s saved) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return put(savedValue, string(b))
}

func openUntil() time.Time {
	n, err := strconv.ParseInt(text(openValue), 10, 64)
	return within(time.Unix(n, 0), err)
}

// Get reads the state. Everybody may.
func Get() State {
	s := State{Supported: true, VPNs: []string{}}
	x, err := load()
	if err != nil {
		return s
	}
	s.On, s.VPNs, s.Error = true, x.VPNs, text(errorValue)
	if t := openUntil(); !t.IsZero() {
		s.Open = t.Unix()
	}
	return s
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

func stop(m *mgr.Mgr) error {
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

// remove frees the computer. It goes on after an error, because what is left
// would keep the internet closed for good.
func remove() error {
	m, err := mgr.Connect()
	if err == nil {
		err = stop(m)
		m.Disconnect()
	}
	for _, v := range []string{savedValue, openValue, errorValue, readyValue} {
		put(v, "")
	}
	netsetup.SetServers(nil)
	return errors.Join(err, filter(nil))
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
	for _, k := range s.Known {
		for _, e := range k.Servers {
			proto := wf.IPProtoUDP
			if e.Proto == "tcp" {
				proto = wf.IPProtoTCP
			}
			for _, ip := range e.IPs {
				out = append(out, rule{name: "the server of a VPN", weight: 8, action: wf.ActionPermit, v4: ip.Is4(), v6: ip.Is6(),
					own: []*wf.Match{is(wf.FieldIPRemoteAddress, ip), is(wf.FieldIPProtocol, proto), is(wf.FieldIPRemotePort, e.Port)}})
			}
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

func startID(i int) wf.RuleID {
	return wf.RuleID{Data1: 0x3c0f7b00 + uint32(i), Data2: 0x52be, Data3: 0x4e0a, Data4: provider.Data4}
}

const maxStart = 64

// kind is how long a filter stays.
type kind int

const (
	forNow kind = iota // until its session ends
	forGood
	atStart
)

func add(s *wf.Session, r rule, k kind, next func() wf.RuleID) (added []wf.RuleID, err error) {
	put := func(l wf.LayerID, m []*wf.Match) error {
		id := next()
		x := &wf.Rule{ID: id, Name: "Network_Mesh protection: " + r.name, Layer: l, Sublayer: sublayer, Weight: r.weight,
			Action: r.action, Conditions: m, Persistent: k == forGood, BootTime: k == atStart}
		if k != forNow {
			x.Provider = provider
		}
		if err := s.AddRule(x); err != nil {
			return fmt.Errorf("%s: %w", r.name, err)
		}
		added = append(added, id)
		return nil
	}
	for _, f := range []struct {
		on            bool
		out, in, pass wf.LayerID
	}{{r.v4, wf.LayerALEAuthConnectV4, wf.LayerALEAuthRecvAcceptV4, wf.LayerIPForwardV4}, {r.v6, wf.LayerALEAuthConnectV6, wf.LayerALEAuthRecvAcceptV6, wf.LayerIPForwardV6}} {
		if !f.on {
			continue
		}
		if r.own != nil || r.allOwn {
			if err := errors.Join(put(f.out, r.own), put(f.in, r.own)); err != nil {
				return added, err
			}
		}
		if r.passing != nil || r.allPassing {
			if err := put(f.pass, r.passing); err != nil {
				return added, err
			}
		}
	}
	return added, nil
}

func anyID() wf.RuleID {
	id, _ := windows.GenerateGUID()
	return wf.RuleID(id)
}

// filter replaces all filters. Without any, nothing is left in Windows.
func filter(rules []rule) (err error) {
	s, err := wf.New(&wf.Options{Name: "Network_Mesh"})
	if err != nil {
		return err
	}
	defer s.Close()
	old, err := ours(s)
	if err != nil {
		return err
	}
	if len(rules) > 0 {
		s.AddProvider(&wf.Provider{ID: provider, Name: "Network_Mesh", Persistent: true}) // may be there
		s.AddSublayer(&wf.Sublayer{ID: sublayer, Name: "Network_Mesh: no internet without a VPN", Provider: provider, Persistent: true, Weight: 0xffe0})
	}
	var added []wf.RuleID
	for _, r := range rules {
		ids, err := add(s, r, forGood, anyID)
		added = append(added, ids...)
		if err != nil {
			for _, id := range added {
				s.DeleteRule(id)
			}
			return err
		}
	}
	for _, id := range old { // only now, so that there is no gap
		if err := s.DeleteRule(id); err != nil {
			return err
		}
	}
	for i := range maxStart {
		s.DeleteRule(startID(i)) // may not be there
	}
	n := 0
	for _, r := range starting(rules) {
		if _, err := add(s, r, atStart, func() wf.RuleID { n++; return startID(n - 1) }); err != nil {
			return fmt.Errorf("at the start of Windows: %w", err)
		}
	}
	if len(rules) == 0 {
		s.DeleteSublayer(sublayer)
		s.DeleteProvider(provider)
	}
	return nil
}

func ours(s *wf.Session) (out []wf.RuleID, err error) {
	rules, err := s.Rules()
	for _, r := range rules {
		if r.Provider == provider {
			out = append(out, r.ID)
		}
	}
	return out, err
}

// opening lets everything through for as long as it is not closed. It ends with
// this process too.
func opening() (*wf.Session, error) {
	s, err := wf.New(&wf.Options{Name: "Network_Mesh", Dynamic: true})
	if err != nil {
		return nil, err
	}
	if _, err := add(s, rule{name: "open for a while", weight: 15, action: wf.ActionPermit, v4: true, v6: true, allOwn: true, allPassing: true}, forNow, anyID); err != nil {
		s.Close()
		return nil, err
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
	end, done := make(chan struct{}), make(chan error, 1)
	go func() { done <- keep(end) }()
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
				close(end)
				<-done
				return false, 0
			}
		}
	}
}

func keep(end <-chan struct{}) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	s, err := load()
	if err != nil {
		return err
	}
	var (
		looked, counted time.Time
		last            string
		count           int
		free            *wf.Session
	)
	defer func() {
		if free != nil {
			free.Close()
		}
	}()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		if time.Since(looked) > 20*time.Second {
			now, err := look(s, ask)
			if err != nil && len(s.Known) == 0 { // the very first time
				put(errorValue, err.Error())
				return err
			}
			if !now.equal(s) {
				s = now
				store(s)
			}
			looked = time.Now()
			hosts := map[string]string{}
			for _, k := range s.Known {
				for _, e := range k.Servers {
					if _, err := netip.ParseAddr(e.Host); err != nil && len(e.IPs) > 0 {
						hosts[strings.ToLower(e.Host)] = e.IPs[0].String()
					}
				}
			}
			netsetup.SetServers(hosts) // or a VPN without an address cannot connect
		}
		rules, err := plan(s, s.luids(), exe)
		if err == nil {
			text := ""
			for _, r := range rules {
				text += fmt.Sprintf("%s %v %v\n", r.name, r.own, r.passing)
			}
			if time.Since(counted) > 10*time.Second && last == text { // somebody may delete them
				counted = time.Now()
				if n, err := number(); err == nil && n != count {
					last = ""
				}
			}
			if text != last {
				if err = filter(rules); err == nil {
					last = text
					count, err = number()
				}
			}
		}
		if err != nil {
			put(errorValue, err.Error())
		} else {
			put(errorValue, "")
			put(readyValue, "1")
		}
		if want := !openUntil().IsZero(); want != (free != nil) {
			if want {
				free, _ = opening()
			} else {
				free.Close()
				free = nil
			}
		}
		select {
		case <-tick.C:
		case <-end:
			return nil
		}
	}
}

func number() (int, error) {
	s, err := wf.New(&wf.Options{Name: "Network_Mesh"})
	if err != nil {
		return 0, err
	}
	defer s.Close()
	l, err := ours(s)
	return len(l), err
}

// Reapply is for systems where an update has to renew the rules.
func Reapply() error { return nil }
