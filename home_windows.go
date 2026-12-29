//go:build !headless

package main

import (
	"net/netip"
	"network-mesh/internal/api"
	"slices"
	"strings"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/home"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/vpn"
)

func (w *window) homeState() *home.State {
	var s home.State
	if w.call("GET", "home", nil, &s) != nil || !s.Supported {
		return nil
	}
	return &s
}

// setHome changes the settings of the engine and has the administrator set
// Windows up for them.
func (w *window) setHome(id string) error {
	var next *config.Home
	greedy := false
	if id == home.Direct {
		l, err := home.Find()
		if err != nil {
			return err
		}
		next = &config.Home{VPN: id, Iface: l.Iface, Prefix: netip.PrefixFrom(l.Prefix.Addr(), l.Prefix.Bits()).String(), Router: l.Router.String(), MAC: l.MAC}
	} else if id != "" {
		dev := func() string {
			w.findVPNs()
			for _, v := range w.vpns.Load().VPNs {
				if v.ID == id && v.On && len(v.Devs) > 0 {
					return v.Devs[0]
				}
			}
			return ""
		}
		name := dev()
		if name == "" {
			return home.ErrOff
		}
		l, err := home.Find()
		if err != nil {
			return err
		}
		greedy = slices.Contains(netsetup.Greedy(), name)
		next = &config.Home{VPN: id, Net: config.SystemPrefix + name, Iface: l.Iface, Prefix: netip.PrefixFrom(l.Prefix.Addr(), l.Prefix.Bits()).String(), Router: l.Router.String(), MAC: l.MAC, Shared: greedy}
	}
	var out struct{ Was *config.Home }
	if err := w.call("POST", "home/set", map[string]*config.Home{"home": next}, &out); err != nil {
		return err
	}
	if err := w.permit(false); err != nil {
		// Windows is still set up as before, so the window has to say the same.
		w.call("POST", "home/set", map[string]*config.Home{"home": out.Was}, &struct{}{})
		return err
	}
	was := out.Was
	if next != nil && was != nil && was.VPN == id && was.Shared {
		next.Shared = true
		if err := w.call("POST", "home/set", map[string]*config.Home{"home": next}, &struct{}{}); err != nil {
			return err
		}
	}
	if greedy {
		if err := w.shareVPN(id, true); err != nil {
			return err
		}
		for range 40 { // it connects anew
			if time.Sleep(500 * time.Millisecond); !slices.Contains(netsetup.Greedy(), strings.TrimPrefix(next.Net, config.SystemPrefix)) {
				break
			}
		}
	}
	w.findVPNs()
	if was != nil && was.Shared && was.VPN != id && slices.ContainsFunc(w.vpns.Load().VPNs, func(v vpn.VPN) bool { return v.ID == was.VPN }) {
		return w.shareVPN(was.VPN, false)
	}
	return nil
}

// shareVPN restarts the VPN, which must not look like a failure. One that has
// broken off is not restarted, and stays on its way back.
func (w *window) shareVPN(id string, on bool) error {
	run := func() error { return vpn.Share(w.target.Exe, id, on) }
	if w.care.guard.States()[id].Lost != nil {
		return run()
	}
	return w.byUser(id, true, run)
}

func (w *window) freeHome(on bool) error {
	var out struct{}
	return w.call("POST", "home/free", map[string]bool{"enabled": on}, &out)
}

// wifiHost is only for Linux so far.
func wifiHost(*window, *api.HomeHost) {}
