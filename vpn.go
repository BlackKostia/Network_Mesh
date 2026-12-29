//go:build !headless

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"network-mesh/internal/config"
	"network-mesh/internal/elevate"
	"network-mesh/internal/engine"
	"network-mesh/internal/netsetup"
	"network-mesh/internal/ovpn"
	"network-mesh/internal/vault"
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
	w.findLock(l)
}

func (w *window) watchVPNs() {
	for {
		w.findVPNs()
		w.look(*w.vpns.Load())
		pause := 5 * time.Second
		if slices.ContainsFunc(w.vpns.Load().VPNs, func(v vpn.VPN) bool { return v.Wait != "" }) || w.care.guard.Returning() {
			pause = time.Second
		}
		time.Sleep(pause)
	}
}

func declined(err error) error {
	switch {
	case errors.Is(err, elevate.ErrDeclined):
		return &config.Error{Code: "no_admin"}
	case err != nil && strings.Contains(err.Error(), netsetup.ErrNotInstalled.Error()): // the administrator's part gives text
		return &config.Error{Code: "not_installed"}
	}
	return err
}

func (w *window) setVPN(id string, on bool) error {
	err := w.byUser(id, on, func() error { return vpn.Set(w.target.Exe, id, on) })
	w.findVPNs()
	return declined(err)
}

func (w *window) onlyVPN(id string, on bool) error {
	err := w.byUser(id, true, func() error { return vpn.SetOnly(w.target.Exe, id, on) })
	w.findVPNs()
	return declined(err)
}

func (w *window) aloneVPN(id string) error {
	err := w.byUser(id, true, func() error { return vpn.EndTwin(w.target.Exe, id) })
	w.findVPNs()
	return declined(err)
}

func (w *window) answerVPN(id string, a ovpn.Answer) error {
	err := w.byUser(id, true, func() error { return vpn.Answer(id, a) })
	w.findVPNs()
	return err
}

func (w *window) forgetVPN(id string) error {
	err := vpn.ForgetLogin(id)
	w.findVPNs()
	return err
}

// importVPN adds a connection. With key, the public part of the key that waits
// for a new connection, that key goes into the text.
func (w *window) importVPN(dir, name, text, key string) (id string, err error) {
	if key == "" {
		return w.addVPN(name, text)
	}
	err = vpn.UseKey(vault.Open(dir, false), dir, key, text, func(whole string) error {
		id, err = w.addVPN(name, whole)
		return err
	})
	return id, err
}

// addVPN lets the user choose a configuration file.
// It can also be given a text, for a WireGuard connection that was typed in.
func (w *window) addVPN(name, text string) (string, error) {
	if text != "" {
		if !vpnNameRE.MatchString(name) {
			return "", &config.Error{Code: "bad_vpn_name", Detail: name}
		}
		dir, err := os.MkdirTemp("", "network-mesh-")
		if err != nil {
			return "", err
		}
		path := filepath.Join(dir, name+".conf") // the system names the connection after it
		defer func() { os.Remove(path); os.Remove(dir) }()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			return "", err
		}
		id, err := vpn.Import(path)
		w.findVPNs()
		return id, declined(err)
	}
	path, err := runtime.OpenFileDialog(w.ctx, runtime.OpenDialogOptions{
		Filters: []runtime.FileFilter{{DisplayName: "OpenVPN, WireGuard", Pattern: "*.ovpn;*.conf"}},
	})
	if err != nil || path == "" {
		return "", err
	}
	return w.importFile(path)
}

// importFile remembers the file, because it may need a program first.
func (w *window) importFile(path string) (string, error) {
	w.waiting.Store(path)
	id, err := vpn.Import(path)
	w.findVPNs()
	return id, declined(err)
}

// provideVPN installs or starts the program that a kind of network needs. A
// second request waits for the first one and then finds the program there.
func (w *window) provideVPN(kind string) error {
	w.provides.Lock()
	defer w.provides.Unlock()
	err := w.byUser("", true, func() error { return vpn.Provide(w.target.Exe, kind) })
	w.findVPNs()
	return declined(err)
}

// vpnNameRE also has to suit the name of a network adapter.
var vpnNameRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,15}$`)

// removeVPN deletes a connection and what leads through it.
func (w *window) removeVPN(id string) error {
	if err := w.byUser(id, false, func() error { return vpn.Remove(id) }); err != nil {
		return declined(err)
	}
	w.findVPNs()
	var out struct{}
	return w.call("POST", "network/forget", map[string]string{"id": id}, &out)
}

// applyMode turns on what a mode lists. VPNs come first, because bridges and
// sites may need them.
func (w *window) applyMode(id string) error {
	var s engine.State
	if err := w.call("GET", "state", nil, &s); err != nil {
		return err
	}
	var failed error
	for _, m := range s.Modes {
		if m.ID != id || m.VPNs == nil {
			continue
		}
		w.findVPNs()
		for _, on := range []bool{false, true} {
			for _, v := range w.vpns.Load().VPNs {
				if v.System && !slices.Contains(m.VPNs, v.ID) && !slices.Contains(m.VPNs, "-"+v.ID) {
					continue // the mode is older than this switch and says nothing
				}
				if !on && !v.On && !v.Fixed && !slices.Contains(m.VPNs, v.ID) {
					w.leaveVPN(v.ID) // it may be on its way back
				}
				if v.Fixed || v.On == on || slices.Contains(m.VPNs, v.ID) != on || errors.Is(failed, elevate.ErrDeclined) {
					continue
				}
				if err := w.byUser(v.ID, on, func() error { return vpn.Set(w.target.Exe, v.ID, on) }); err != nil {
					failed = err
				}
			}
		}
		w.findVPNs()
	}
	var out struct{}
	if err := w.call("POST", "mode/apply", map[string]string{"id": id}, &out); err != nil {
		return err
	}
	return declined(failed)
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

func getVPN(id string) (vpn.Settings, error) {
	s, err := vpn.Get(id)
	return s, declined(err)
}

func vpnSecrets(id string) (vpn.Keys, error) {
	k, err := vpn.Secrets(id)
	return k, declined(err)
}

func (w *window) saveVPN(s vpn.Settings) error {
	err := w.byUser(s.ID, true, func() error { return vpn.Save(s) })
	w.findVPNs()
	return declined(err)
}

func (w *window) confirmVPN(id string, keep bool) error {
	if keep {
		vpn.Keep(id)
		return nil
	}
	err := w.byUser(id, true, func() error { return vpn.Undo(id) })
	w.findVPNs()
	return declined(err)
}

func (w *window) zeroTier(args []string) ([]vpn.ZTNetwork, error) {
	l, err := vpn.ZeroTier(w.target.Exe, args...)
	return l, declined(err)
}

func (w *window) netBird(server, key string) error {
	err := vpn.JoinNetBird(server, key)
	w.findVPNs()
	return err
}

func (w *window) waitingFile() string {
	path, _ := w.waiting.Load().(string)
	return path
}

// askVault has the system give or take the key of the saved passwords, and
// then tells the engine, which may be another process.
func (w *window) askVault(action string) error {
	if err := vaultAction(w.target.Dir, action); err != nil {
		return err
	}
	var out struct{}
	return w.call("POST", "secrets/look", struct{}{}, &out)
}
