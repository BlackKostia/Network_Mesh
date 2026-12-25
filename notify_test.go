//go:build !headless

package main

import (
	"slices"
	"testing"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/engine"
)

func TestWatcher(t *testing.T) {
	w := newWatcher()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	state := func(net, bridge string) engine.State {
		s := engine.State{Settings: config.Settings{Language: "en"}}
		s.Profiles = []engine.ProfileState{{Profile: config.Profile{ID: "a", Name: "Work", Enabled: true}, State: net}}
		s.Bridges = []engine.BridgeState{{Bridge: config.Bridge{ID: "b", Name: "NAS", Enabled: true}, LinkState: engine.LinkState{State: bridge}}}
		return s
	}
	step := func(after time.Duration, s engine.State, want ...string) {
		t.Helper()
		now = now.Add(after)
		if got := w.look(s, now); !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	step(0, state("starting", "waiting"))
	step(20*time.Second, state("on", "on"))
	step(time.Second, state("starting", "on")) // short interruption
	step(5*time.Second, state("on", "on"))
	step(time.Second, state("starting", "error"))
	step(11*time.Second, state("starting", "error"), "Network “Work” disconnected", "Bridge “NAS” does not work")
	step(20*time.Second, state("starting", "error"))
	step(time.Second, state("on", "on"))
	step(11*time.Second, state("on", "on"), "Network “Work” works again")
	soon := state("on", "on")
	ends := now.Add(13 * time.Second)
	soon.Bridges[0].Expires = &ends
	step(5*time.Second, soon)
	off := state("on", "off")
	off.Bridges[0].Enabled = false
	step(9*time.Second, off, "The time of bridge “NAS” is up, it is off now")
	step(time.Second, off)
	key := state("on", "on")
	expiry := now.Add(48 * time.Hour)
	key.Profiles[0].KeyEnds = &expiry
	step(time.Second, key, "The sign-in to “Work” expires on "+expiry.Local().Format("02.01"))
	step(time.Second, key)
}
