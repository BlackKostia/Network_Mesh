//go:build !headless && !windows

package main

import (
	"context"
	"runtime"

	"network-mesh/internal/api"
	"network-mesh/internal/home"
)

func (w *window) homeState() *home.State {
	s := home.Get()
	if !s.Supported {
		return nil
	}
	return &s
}

func (w *window) setHome(vpn string) error {
	wifi := home.Get().WiFi
	if wifi && vpn == "" { // first, so that its devices never go without the VPN
		if err := home.RemoveWiFi(); err != nil {
			return err
		}
	}
	err := home.Set(w.target.Exe, vpn, "")
	if err == nil && wifi && vpn != "" {
		err = home.RemoveWiFi()
	}
	return err
}

func wifiHost(w *window, h *api.HomeHost) {
	if runtime.GOOS != "linux" {
		return
	}
	h.WiFi = home.LookWiFi
	h.SetWiFi = func(ctx context.Context, vpn, name, password string) error {
		iface, err := home.MakeWiFi(ctx, name, password)
		if err != nil {
			return homeError(err)
		}
		was := home.Get()
		if err = home.Set(w.target.Exe, vpn, iface); err != nil && !was.WiFi {
			home.RemoveWiFi() // or its devices would go without the VPN
		}
		return homeError(err)
	}
}

func (w *window) freeHome(on bool) error { return home.Free(w.target.Exe, on) }
