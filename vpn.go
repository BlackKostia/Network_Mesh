//go:build !headless

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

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

// importVPN lets the user choose a configuration file.
func (w *window) importVPN() error {
	path, err := runtime.OpenFileDialog(w.ctx, runtime.OpenDialogOptions{
		Filters: []runtime.FileFilter{{DisplayName: "OpenVPN, WireGuard", Pattern: "*.ovpn;*.conf"}},
	})
	if err != nil || path == "" {
		return err
	}
	err = vpn.Import(path)
	w.findVPNs()
	return err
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

// vpnList adds the time that is left for changes on trial.
func (w *window) vpnList() *vpn.List {
	l := w.vpns.Load()
	if l == nil {
		return nil
	}
	out := *l
	out.VPNs = slices.Clone(l.VPNs)
	for i := range out.VPNs {
		out.VPNs[i].Trial = vpn.Trial(out.VPNs[i].ID)
	}
	return &out
}

func (w *window) saveVPN(s vpn.Settings) error {
	err := vpn.Save(s)
	w.findVPNs()
	return err
}

func (w *window) confirmVPN(id string, keep bool) error {
	if keep {
		vpn.Keep(id)
		return nil
	}
	err := vpn.Undo(id)
	w.findVPNs()
	return err
}

func (w *window) zeroTier(args []string) ([]vpn.ZTNetwork, error) {
	l, err := vpn.ZeroTier(w.target.Exe, args...)
	return l, declined(err)
}
