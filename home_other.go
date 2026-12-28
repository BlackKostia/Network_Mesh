//go:build !headless && !windows

package main

import "network-mesh/internal/home"

func (w *window) homeState() *home.State {
	s := home.Get()
	if !s.Supported {
		return nil
	}
	return &s
}

func (w *window) setHome(vpn string) error { return home.Set(w.target.Exe, vpn) }

func (w *window) freeHome(on bool) error { return home.Free(w.target.Exe, on) }
