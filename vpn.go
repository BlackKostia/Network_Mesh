//go:build !headless

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/elevate"
	"network-mesh/internal/vpn"
)

// vpnFile remembers what the administrator has found in protected folders.
func (w *window) vpnFile() string { return filepath.Join(w.target.Dir, "vpn.json") }

func (w *window) findVPNs() {
	var known []string
	if b, err := os.ReadFile(w.vpnFile()); err == nil {
		json.Unmarshal(b, &known)
	}
	l := vpn.Find(known)
	w.vpns.Store(&l)
}

func (w *window) watchVPNs() {
	for ; ; time.Sleep(5 * time.Second) {
		w.findVPNs()
	}
}

func declined(err error) error {
	if errors.Is(err, elevate.ErrDeclined) {
		return &config.Error{Code: "no_admin"}
	}
	return err
}

func (w *window) setVPN(id string, on bool) error {
	err := vpn.Set(w.target.Exe, id, on)
	w.findVPNs()
	return declined(err)
}

func (w *window) scanVPNs() error {
	known, err := vpn.Scan(w.target.Exe)
	if err != nil {
		return declined(err)
	}
	b, err := json.Marshal(known)
	if err == nil {
		err = os.WriteFile(w.vpnFile(), b, 0o600)
	}
	w.findVPNs()
	return err
}
