//go:build !headless

package main

import (
	"strings"

	"network-mesh/internal/api"
	"network-mesh/internal/config"
	"network-mesh/internal/home"
	"network-mesh/internal/netsetup"
)

func (w *window) homeState() *home.State {
	s := home.Get()
	if !s.Supported {
		return nil
	}
	return &s
}

func (w *window) homeHost() *api.HomeHost {
	return &api.HomeHost{
		Look: func() (*home.Numbers, error) { n, err := home.Look(); return n, homeError(err) },
		Set:  func(vpn string) error { return homeError(home.Set(w.target.Exe, vpn)) },
		Free: func(on bool) error { return homeError(home.Free(w.target.Exe, on)) },
	}
}

func homeError(err error) error {
	if err == nil {
		return nil
	}
	// The administrator's part gives text.
	for text, code := range map[string]string{
		"nftables is not installed": "lock_nft", "systemd is needed": "lock_systemd", netsetup.ErrNotInstalled.Error(): "not_installed",
		home.ErrNoLAN.Error(): "home_lan", home.ErrOff.Error(): "home_off",
	} {
		if strings.Contains(err.Error(), text) {
			return &config.Error{Code: code}
		}
	}
	return declined(err)
}
