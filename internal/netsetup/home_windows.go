package netsetup

import (
	"errors"
	"net/netip"
	"slices"
	"syscall"

	"github.com/tailscale/wf"
	"golang.org/x/sys/windows"
)

// HomeWorks says whether devices at home can use this computer as their gateway.
const HomeWorks = true

// Devices at home that use this computer as their gateway arrive on the adapter
// for programs, and the app carries them on through the VPN. Without the app or
// the service they must not go past it, so this rule stays in Windows whatever
// becomes of those. Other networks of this computer stay open to them only if
// it was a router before. The IDs are known, because the list of Windows may hold what
// cannot be read.
var (
	homeProvider = wf.ProviderID(homeID(0))
	homeLayer    = wf.SublayerID(homeID(1))
	homePrivate  = prefixes("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16")
)

func homeID(n uint32) windows.GUID {
	return windows.GUID{Data1: 0x7d2e5b00 + n, Data2: 0x41ac, Data3: 0x4f63, Data4: [8]byte{0x92, 0x18, 0x5a, 0xc0, 0x3d, 0x71, 0xee, 0x4b}}
}

func same(f wf.FieldID, v any) *wf.Match {
	return &wf.Match{Field: f, Op: wf.MatchTypeEqual, Value: v}
}

// guardHome closes the way of the devices, or takes the rules away if home is
// nil.
func guardHome(home *Home) error {
	s, err := wf.New(&wf.Options{Name: "Network_Mesh"})
	if err != nil {
		return err
	}
	defer s.Close()
	drop := func(n uint32) error {
		err := s.DeleteRule(wf.RuleID(homeID(n)))
		if errors.Is(err, syscall.Errno(windows.FWP_E_FILTER_NOT_FOUND)) {
			return nil
		}
		return err
	}
	const closed, open, shortcut = 16, 17, 32 // the first rule of each kind
	if home == nil {
		err := errors.Join(drop(closed), drop(shortcut), drop(shortcut+1))
		for i := range homePrivate {
			err = errors.Join(err, drop(open+uint32(i)))
		}
		if err == nil {
			s.DeleteSublayer(homeLayer)
			s.DeleteProvider(homeProvider)
		}
		return err
	}
	s.AddProvider(&wf.Provider{ID: homeProvider, Name: "Network_Mesh", Persistent: true}) // may be there
	s.AddSublayer(&wf.Sublayer{ID: homeLayer, Name: "Network_Mesh: a VPN for devices at home", Provider: homeProvider, Persistent: true, Weight: 0xffd0})
	add := func(n uint32, weight uint64, action wf.Action, m ...*wf.Match) error {
		if err := drop(n); err != nil {
			return err
		}
		return s.AddRule(&wf.Rule{ID: wf.RuleID(homeID(n)), Name: "Network_Mesh: devices at home only through the VPN", Layer: wf.LayerIPForwardV4,
			Sublayer: homeLayer, Provider: homeProvider, Persistent: true, Weight: weight, Action: action, Conditions: m})
	}
	from := same(wf.FieldIPSourceAddress, netip.MustParsePrefix(home.Prefix))
	if err := add(closed, 1, wf.ActionBlock, from); err != nil {
		return err
	}
	// Windows sees that the router is in the same network, and would tell the
	// devices to go there by themselves. They could keep to that when they have to
	// use the VPN again.
	kind := same(wf.FieldIPLocalPort, uint16(5))
	for i, r := range []wf.Rule{
		{Layer: wf.LayerOutboundICMPErrorV4, Conditions: []*wf.Match{kind}},
		{Layer: wf.LayerOutboundTransportV4, Conditions: []*wf.Match{kind, same(wf.FieldIPProtocol, wf.IPProtoICMP)}},
	} {
		id := shortcut + uint32(i)
		if err := drop(id); err != nil {
			return err
		}
		r.ID, r.Name, r.Sublayer, r.Provider, r.Persistent, r.Weight, r.Action = wf.RuleID(homeID(id)), "Network_Mesh: devices at home keep their gateway", homeLayer, homeProvider, true, 1, wf.ActionBlock
		if err := s.AddRule(&r); err != nil {
			return err
		}
	}
	routed := routedBefore(home.Iface)
	for i, p := range homePrivate {
		if !routed {
			if err := drop(open + uint32(i)); err != nil {
				return err
			}
			continue
		}
		if err := add(open+uint32(i), 2, wf.ActionPermit, from, same(wf.FieldIPDestinationAddress, p)); err != nil {
			return err
		}
	}
	return nil
}

// routedBefore reports whether an adapter passes packets on without us.
func routedBefore(name string) bool {
	luid, _, ok := adapter(name)
	if !ok {
		return false
	}
	row, err := luid.IPInterface(windows.AF_INET)
	return err == nil && row.ForwardingEnabled && !slices.Contains(forwardedByUs(), name)
}
