package vpn

import (
	"errors"
	"log"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/tailscale/wf"
	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// A WireGuard network with the whole internet closes all other ways out of the
// computer. Beside a VPN that is left to chosen programs it cannot, see arrange,
// so these filters of Windows do in its place what matters: the provider hears
// no names of sites, and IPv6 does not go past a VPN that has only IPv4. They
// end with the process that has set them.

// screen holds the filters.
type screen struct {
	s      *wf.Session
	layer  wf.SublayerID
	passed map[uint64]bool // adapters that are open
}

// physical are the kinds of adapters that lead to a provider: cable, Wi-Fi and
// mobile networks. Those of VPNs mostly have a kind of their own.
var physical = []uint32{6, 71, 243, 244}

var (
	homeV4 = []string{"10.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16", "224.0.0.0/4", "255.255.255.255/32"}
	homeV6 = []string{"fc00::/7", "fe80::/10", "ff00::/8"}
)

func equal(f wf.FieldID, v any) *wf.Match {
	return &wf.Match{Field: f, Op: wf.MatchTypeEqual, Value: v}
}

func (s *screen) add(name string, weight uint64, action wf.Action, l wf.LayerID, m ...*wf.Match) error {
	id, err := windows.GenerateGUID()
	if err != nil {
		return err
	}
	return s.s.AddRule(&wf.Rule{ID: wf.RuleID(id), Name: "Network_Mesh: " + name, Layer: l, Sublayer: s.layer, Weight: weight, Action: action, Conditions: m})
}

func names() []*wf.Match {
	return []*wf.Match{equal(wf.FieldIPRemotePort, uint16(53)), equal(wf.FieldIPProtocol, wf.IPProtoUDP), equal(wf.FieldIPProtocol, wf.IPProtoTCP)}
}

func providers() (m []*wf.Match) {
	for _, k := range physical {
		m = append(m, equal(wf.FieldInterfaceType, k))
	}
	return m
}

// closeNames keeps the names of sites from the provider.
func (s *screen) closeNames() error {
	for _, l := range []wf.LayerID{wf.LayerALEAuthConnectV4, wf.LayerALEAuthRecvAcceptV4, wf.LayerALEAuthConnectV6, wf.LayerALEAuthRecvAcceptV6} {
		if err := s.add("names of sites", 7, wf.ActionBlock, l, append(names(), providers()...)...); err != nil {
			return err
		}
	}
	return nil
}

// isUp tells whether the adapter of a VPN works.
func isUp(name string) bool {
	list, err := winipcfg.GetAdaptersAddresses(windows.AF_UNSPEC, winipcfg.GAAFlagIncludeAllInterfaces)
	return err == nil && slices.ContainsFunc(list, func(a *winipcfg.IPAdapterAddresses) bool {
		return a.FriendlyName() == name && a.OperStatus == winipcfg.IfOperStatusUp
	})
}

// newScreen closes the ways past a VPN, but not yet the names of sites. everything also closes the internet
// itself, for the moments in which that VPN is off to start again.
func newScreen(closeV6, everything bool) (_ *screen, err error) {
	session, err := wf.New(&wf.Options{Name: "Network_Mesh: beside a VPN", Dynamic: true})
	if err != nil {
		return nil, err
	}
	s := &screen{s: session, passed: map[uint64]bool{}}
	defer func() {
		if err != nil {
			session.Close()
		}
	}()
	id, err := windows.GenerateGUID()
	if err != nil {
		return nil, err
	}
	s.layer = wf.SublayerID(id)
	if err := session.AddSublayer(&wf.Sublayer{ID: s.layer, Name: "Network_Mesh: beside a VPN", Weight: 0xffd0}); err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	// The services that carry VPNs run as the system. The window does not, and
	// what it does for programs has to stay inside.
	system, err := windows.SecurityDescriptorFromString("O:SYG:SYD:(A;;CC;;;SY)")
	if err != nil {
		return nil, err
	}
	kinds := providers()
	type side struct {
		layers []wf.LayerID
		home   []string
		close  bool
	}
	for _, x := range []side{
		{[]wf.LayerID{wf.LayerALEAuthConnectV4, wf.LayerALEAuthRecvAcceptV4}, homeV4, everything},
		{[]wf.LayerID{wf.LayerALEAuthConnectV6, wf.LayerALEAuthRecvAcceptV6}, homeV6, everything || closeV6},
	} {
		for _, l := range x.layers {
			add := func(name string, weight uint64, action wf.Action, m ...*wf.Match) {
				if err == nil {
					err = s.add(name, weight, action, l, m...)
				}
			}
			add("this computer", 9, wf.ActionPermit, &wf.Match{Field: wf.FieldFlags, Op: wf.MatchTypeFlagsAllSet, Value: wf.ConditionFlagIsLoopback})
			for _, app := range []string{exe, openvpnExe(), programFiles("OpenVPN", "bin", "openvpn.exe")} {
				a, aerr := wf.AppID(app)
				if aerr != nil {
					continue // it is not here
				}
				for _, a := range slices.Compact([]string{a, strings.ToLower(a)}) {
					if app == exe {
						add("the services of VPNs", 8, wf.ActionPermit, equal(wf.FieldALEAppID, a), equal(wf.FieldALEUserID, system))
					} else {
						add("the services of VPNs", 8, wf.ActionPermit, equal(wf.FieldALEAppID, a))
					}
				}
			}
			// The VPN has to find its server, and it is another service of Windows
			// that asks for the name. closeNames ends this.
			add("names of servers", 6, wf.ActionPermit, names()...)
			if !x.close {
				continue
			}
			for _, p := range x.home {
				add("the home network", 5, wf.ActionPermit, equal(wf.FieldIPRemoteAddress, netip.MustParsePrefix(p)))
			}
			add("past the VPN", 1, wf.ActionBlock, kinds...)
		}
	}
	if err != nil {
		return nil, err
	}
	s.look()
	return s, nil
}

// look opens the adapters of VPNs that Windows takes for a cable.
func (s *screen) look() {
	list, err := winipcfg.GetAdaptersAddresses(windows.AF_UNSPEC, winipcfg.GAAFlagIncludeAllInterfaces)
	if err != nil {
		return
	}
	for _, a := range list {
		luid := uint64(a.LUID)
		if s.passed[luid] || !slices.ContainsFunc([]string{"TAP-", "ZeroTier", "OpenVPN", "WireGuard", "Wintun"}, func(p string) bool { return strings.HasPrefix(a.Description(), p) }) {
			continue
		}
		s.passed[luid] = true
		for _, l := range []wf.LayerID{wf.LayerALEAuthConnectV4, wf.LayerALEAuthRecvAcceptV4, wf.LayerALEAuthConnectV6, wf.LayerALEAuthRecvAcceptV6} {
			if err := s.add("through a VPN", 8, wf.ActionPermit, l, equal(wf.FieldIPLocalInterface, luid)); err != nil {
				log.Print(err)
			}
		}
	}
}

// keep closes the names once the VPN is there, and looks for new adapters until
// the process ends.
func (s *screen) keep(name string) {
	for !isUp(name) {
		time.Sleep(50 * time.Millisecond)
	}
	if err := s.closeNames(); err != nil {
		// Rather no VPN than one with a hole that nobody knows of.
		log.Print("Names of sites would go past the VPN: ", err)
		os.Exit(1)
	}
	for {
		time.Sleep(3 * time.Second)
		s.look()
	}
}

// again starts a running connection anew while the internet is closed, so that
// nothing goes past it meanwhile.
func again(name string) error {
	s, err := newScreen(true, true)
	if err != nil {
		return err
	}
	defer s.s.Close()
	if err := restartWireGuard(name); err != nil {
		return errors.New(fell + ": " + name + ": " + err.Error())
	}
	return nil
}
