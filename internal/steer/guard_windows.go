package steer

import (
	"net/netip"
	"slices"
	"strings"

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

// Guarded are the files of a program and the adapters it may use.
type Guarded struct {
	Files    []string
	Adapters []uint64
}

// Equal reports whether two are the same.
func (g Guarded) Equal(o Guarded) bool {
	return slices.Equal(g.Files, o.Files) && slices.Equal(g.Adapters, o.Adapters)
}

// perRule is how many files share one rule of Windows.
const perRule = 100

// Guard replaces the guarded programs. Without any, nothing is left in Windows.
func Guard(programs []Guarded) (err error) {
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
	var added []wf.RuleID
	defer func() {
		if err != nil { // or each try would leave more of them
			for _, id := range added {
				s.DeleteRule(id)
			}
		}
	}()
	for _, p := range programs {
		var apps []*wf.Match // any of them
		for _, f := range p.Files {
			if id, err := wf.AppID(f); err == nil { // else the file is gone
				// Windows compares small letters, but this function of its own
				// makes only Latin letters small.
				for _, id := range slices.Compact([]string{id, strings.ToLower(id)}) {
					apps = append(apps, &wf.Match{Field: wf.FieldALEAppID, Op: wf.MatchTypeEqual, Value: id})
				}
			}
		}
		for some := range slices.Chunk(apps, perRule) {
			ids, err := guard(s, some, p.Adapters)
			added = append(added, ids...)
			if err != nil {
				return err
			}
		}
	}
	added = nil              // they are complete, so they stay whatever comes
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

func guard(s *wf.Session, apps []*wf.Match, adapters []uint64) (added []wf.RuleID, err error) {
	add := func(l wf.LayerID, name string, weight uint64, action wf.Action, more ...*wf.Match) error {
		id, err := windows.GenerateGUID()
		if err != nil {
			return err
		}
		err = s.AddRule(&wf.Rule{
			ID: wf.RuleID(id), Name: "Network_Mesh: " + name, Layer: l, Sublayer: guardLayer, Provider: guardProvider, Persistent: true,
			Weight: weight, Action: action, Conditions: append(slices.Clone(apps), more...),
		})
		if err == nil {
			added = append(added, wf.RuleID(id))
		}
		return err
	}
	for _, l := range []wf.LayerID{wf.LayerALEAuthConnectV4, wf.LayerALEAuthConnectV6, wf.LayerALEAuthRecvAcceptV4, wf.LayerALEAuthRecvAcceptV6} {
		self := netip.MustParsePrefix("127.0.0.0/8")
		if l == wf.LayerALEAuthConnectV6 || l == wf.LayerALEAuthRecvAcceptV6 {
			self = netip.MustParsePrefix("::1/128")
		}
		if err := add(l, "this computer", 3, wf.ActionPermit, &wf.Match{Field: wf.FieldIPRemoteAddress, Op: wf.MatchTypeEqual, Value: self}); err != nil {
			return added, err
		}
		for _, a := range adapters {
			if err := add(l, "its own way", 2, wf.ActionPermit, &wf.Match{Field: wf.FieldIPLocalInterface, Op: wf.MatchTypeEqual, Value: a}); err != nil {
				return added, err
			}
		}
		if err := add(l, "no other way", 1, wf.ActionBlock); err != nil {
			return added, err
		}
	}
	return added, nil
}
