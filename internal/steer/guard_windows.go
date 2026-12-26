package steer

import (
	"net/netip"

	"github.com/tailscale/wf"
	"golang.org/x/sys/windows"
)

// The guard tells Windows itself that a program may use no adapter but ours.
// The rules stay when this program ends, crashes or is not there yet after a
// start of the computer, so a program never falls back to the usual way.
var (
	guardProvider = wf.ProviderID{Data1: 0x6f1d4a52, Data2: 0x90c3, Data3: 0x4b7e, Data4: [8]byte{0xa1, 0x5c, 0x2e, 0x77, 0x0b, 0x93, 0xd9, 0x01}}
	guardLayer    = wf.SublayerID{Data1: 0x6f1d4a52, Data2: 0x90c3, Data3: 0x4b7e, Data4: [8]byte{0xa1, 0x5c, 0x2e, 0x77, 0x0b, 0x93, 0xd9, 0x02}}
)

// Guard replaces the guarded programs. Without any, nothing is left in Windows.
func Guard(adapter uint64, programs []string) error {
	s, err := wf.New(&wf.Options{Name: "Network_Mesh"})
	if err != nil {
		return err
	}
	defer s.Close()
	rules, err := s.Rules()
	if err != nil {
		return err
	}
	var old []wf.RuleID
	for _, r := range rules {
		if r.Provider == guardProvider {
			old = append(old, r.ID)
		}
	}
	if len(programs) > 0 {
		s.AddProvider(&wf.Provider{ID: guardProvider, Name: "Network_Mesh", Persistent: true}) // may be there
		s.AddSublayer(&wf.Sublayer{ID: guardLayer, Name: "Network_Mesh: programs with a way of their own", Provider: guardProvider, Persistent: true, Weight: 0xfff0})
	}
	for _, p := range programs {
		id, err := wf.AppID(p)
		if err != nil {
			return err
		}
		for _, l := range []wf.LayerID{wf.LayerALEAuthConnectV4, wf.LayerALEAuthConnectV6, wf.LayerALEAuthRecvAcceptV4, wf.LayerALEAuthRecvAcceptV6} {
			app := &wf.Match{Field: wf.FieldALEAppID, Op: wf.MatchTypeEqual, Value: id}
			loop := netip.MustParsePrefix("127.0.0.0/8")
			if l == wf.LayerALEAuthConnectV6 || l == wf.LayerALEAuthRecvAcceptV6 {
				loop = netip.MustParsePrefix("::1/128")
			}
			for _, r := range []*wf.Rule{
				{Name: "this computer", Weight: 3, Action: wf.ActionPermit, Conditions: []*wf.Match{app, {Field: wf.FieldIPRemoteAddress, Op: wf.MatchTypeEqual, Value: loop}}},
				{Name: "its own way", Weight: 2, Action: wf.ActionPermit, Conditions: []*wf.Match{app, {Field: wf.FieldIPLocalInterface, Op: wf.MatchTypeEqual, Value: adapter}}},
				{Name: "no other way", Weight: 1, Action: wf.ActionBlock, Conditions: []*wf.Match{app}},
			} {
				g, err := windows.GenerateGUID()
				if err != nil {
					return err
				}
				r.ID, r.Name, r.Layer, r.Sublayer, r.Provider, r.Persistent = wf.RuleID(g), "Network_Mesh: "+r.Name, l, guardLayer, guardProvider, true
				if err := s.AddRule(r); err != nil {
					return err
				}
			}
		}
	}
	for _, id := range old { // only now, so that there is no gap
		if err := s.DeleteRule(id); err != nil {
			return err
		}
	}
	if len(programs) == 0 {
		s.DeleteSublayer(guardLayer)
		s.DeleteProvider(guardProvider)
	}
	return nil
}
