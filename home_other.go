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
	return home.Set(w.target.Exe, vpn, "")
}

func wifiHost(w *window, h *api.HomeHost) {
	if runtime.GOOS != "linux" {
		return
	}
	h.Names = func(macs []string) error { return homeError(home.SetNames(w.target.Exe, macs)) }
	h.WiFi = home.LookWiFi
	h.SetWiFi = func(ctx context.Context, vpn, name, password string) error {
		iface, err := home.PrepareWiFi(ctx, name, password)
		if err != nil {
			return homeError(err)
		}
		was := home.Get()
		if err = home.Set(w.target.Exe, vpn, iface); err != nil && !was.WiFi {
			home.RemoveWiFi() // it has never started
		}
		return homeError(err)
	}
}

func (w *window) freeHome(on bool) error { return home.Free(w.target.Exe, on) }
