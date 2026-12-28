//go:build !headless

package main

import (
	"strings"

	"network-mesh/internal/api"
	"network-mesh/internal/config"
	"network-mesh/internal/home"
	"network-mesh/internal/netsetup"
)

func (w *window) homeHost() *api.HomeHost {
	h := &api.HomeHost{
		Look: func() (*home.Numbers, error) { n, err := home.Look(); return n, homeError(err) },
		Set:  func(vpn string) error { return homeError(w.setHome(vpn)) },
		Free: func(on bool) error { return homeError(w.freeHome(on)) },
	}
	wifiHost(w, h)
	return h
}

func homeError(err error) error {
	if err == nil {
		return nil
	}
	// The administrator's part gives text.
	for text, code := range map[string]string{
		"nftables is not installed": "lock_nft", "systemd is needed": "lock_systemd", netsetup.ErrNotInstalled.Error(): "not_installed",
		home.ErrNoLAN.Error(): "home_lan", home.ErrOff.Error(): "home_off", home.ErrNoWiFi.Error(): "home_wifi",
		home.ErrWiFiName.Error(): "home_wifi_name", home.ErrWiFiPassword.Error(): "home_wifi_password",
	} {
		if strings.Contains(err.Error(), text) {
			return &config.Error{Code: code}
		}
	}
	return declined(err)
}
