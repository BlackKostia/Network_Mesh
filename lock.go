//go:build !headless

package main

import (
	"net/netip"
	"slices"
	"strings"

	"network-mesh/internal/api"
	"network-mesh/internal/config"
	"network-mesh/internal/lock"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/vpn"
)

// findLock reads the state of the protection, and whether the VPNs suit it.
func (w *window) findLock(l vpn.List) {
	s := lock.Get()
	if !s.Supported {
		return
	}
	out := api.Lock{State: s, Whole: []string{}}
	whole := netsetup.Defaults()
	for _, r := range netsetup.Routes() {
		if r.Dst.Bits() == 1 {
			whole = append(whole, r.Iface)
		}
	}
	var devs []string
	for _, v := range l.VPNs {
		if v.On && slices.ContainsFunc(v.Devs, func(d string) bool { return slices.Contains(whole, d) }) {
			out.Whole = append(out.Whole, v.ID)
			if slices.Contains(s.VPNs, v.ID) {
				devs = append(devs, v.Devs...)
			}
		}
	}
	if s.On && len(devs) > 0 {
		names := netsetup.Upstreams()
		for _, d := range devs {
			names = append(names, netsetup.DNSOf(d)...)
		}
		out.NoNames = len(names) > 0 && !slices.ContainsFunc(names, func(ip netip.Addr) bool { return namesWork(ip, devs) })
	}
	w.locked.Store(&out)
}

// namesWork reports whether a name server is one of the VPN or behind it.
func namesWork(ip netip.Addr, devs []string) bool {
	return !ip.IsPrivate() && !ip.IsLinkLocalUnicast() ||
		slices.ContainsFunc(devs, func(d string) bool { return slices.Contains(netsetup.DNSOf(d), ip) }) ||
		slices.ContainsFunc(netsetup.Routes(), func(r netsetup.SysRoute) bool {
			return slices.Contains(devs, r.Iface) && r.Dst.Contains(ip) && r.Dst.Bits() > 1
		})
}

func lockError(err error) error {
	if err == nil {
		return nil
	}
	for text, code := range map[string]string{"nftables is not installed": "lock_nft", "systemd is needed": "lock_systemd", "server of this VPN": "lock_server", netsetup.ErrNotInstalled.Error(): "not_installed"} {
		if strings.Contains(err.Error(), text) {
			return &config.Error{Code: code}
		}
	}
	return declined(err)
}

func (w *window) lockVPNs(ids []string) error {
	err := lock.Set(w.target.Exe, ids)
	w.findVPNs()
	return lockError(err)
}

func (w *window) freeInternet(on bool) error {
	err := lock.Open(w.target.Exe, on)
	w.findVPNs()
	return lockError(err)
}
