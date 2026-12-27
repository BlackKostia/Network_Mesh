//go:build !headless

package main

import (
	"net/netip"
	"slices"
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
	if id != "" {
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
		if slices.Contains(netsetup.Greedy(), name) {
			if err := vpn.Share(w.target.Exe, id); err != nil {
				return err
			}
			for range 40 { // it connects anew
				if name = dev(); name != "" {
					break
				}
				time.Sleep(500 * time.Millisecond)
			}
			if name == "" {
				return home.ErrOff
			}
		}
		next = &config.Home{VPN: id, Net: config.SystemPrefix + name, Iface: l.Iface, Prefix: netip.PrefixFrom(l.Prefix.Addr(), l.Prefix.Bits()).String(), Router: l.Router.String(), MAC: l.MAC}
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
	return nil
}

func (w *window) freeHome(on bool) error {
	var out struct{}
	return w.call("POST", "home/free", map[string]bool{"enabled": on}, &out)
}
