//go:build !headless

package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/engine"
	"network-mesh/internal/vpn"
	"network-mesh/internal/watch"
)

// care looks after the VPNs of the computer: it tells when one breaks off or
// goes silent, and turns it on again.
type care struct {
	guard     *watch.Guard
	eyes      *watch.Eyes
	clock     *watch.Clock
	returning chan string // the IDs of those that are off again or not
	busy      map[string]bool
}

func newCare(dir string) *care {
	return &care{guard: watch.New(), clock: &watch.Clock{Path: filepath.Join(dir, "clock.json"), Starts: watch.Starts}, returning: make(chan string, 64), busy: map[string]bool{}, eyes: &watch.Eyes{
		Ping: func(ctx context.Context, dev string, ip netip.Addr) error { return engine.PingThrough(ctx, dev, ip) },
	}}
}

// leaveFile lists the VPNs that the user does not want to be turned on again.
func (w *window) leaveFile() string { return filepath.Join(w.target.Dir, "vpn-leave.json") }

func (w *window) leftVPNs() (ids []string) {
	if b, err := os.ReadFile(w.leaveFile()); err == nil {
		json.Unmarshal(b, &ids)
	}
	return ids
}

func (w *window) returnVPN(id string, on bool) error {
	w.leaving.Lock()
	defer w.leaving.Unlock()
	ids := slices.DeleteFunc(w.leftVPNs(), func(x string) bool { return x == id })
	if !on {
		ids = append(ids, id)
	}
	b, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	return config.WriteFile(w.leaveFile(), b)
}

// leaveVPN gives up on one that has broken off.
func (w *window) leaveVPN(id string) error {
	return w.byUser(id, false, func() error { return nil })
}

// returns tells for each VPN that can be turned on again whether that is wanted.
func (w *window) returns() map[string]bool {
	out := map[string]bool{}
	if l := w.vpns.Load(); l != nil {
		left := w.leftVPNs()
		for _, v := range l.VPNs {
			if !v.Fixed && vpn.CanReturn(v.ID) {
				out[v.ID] = !slices.Contains(left, v.ID)
			}
		}
	}
	return out
}

// byUser runs what the user does with a VPN, so that it does not look like a
// failure. An empty ID means all of them but those that are on their way back.
func (w *window) byUser(id string, on bool, run func() error) error {
	ids := []string{id}
	if l := w.vpns.Load(); id == "" && l != nil {
		ids = nil
		states := w.care.guard.States()
		for _, v := range l.VPNs {
			if states[v.ID].Lost == nil {
				ids = append(ids, v.ID)
			}
		}
	}
	for _, id := range ids {
		w.care.guard.Turned(id, on, time.Now())
	}
	defer func() {
		for _, id := range ids {
			w.care.guard.Done(id, time.Now())
		}
	}()
	return run()
}

// bringBack turns a VPN on again, unless the user wants it off, which may also
// happen while up is still at work.
func (c *care) bringBack(id string, up, down func() error) error {
	turn, ok := c.guard.Begin(id)
	if !ok {
		return nil
	}
	err := up()
	asks := errors.Is(err, vpn.ErrAsks) // then nothing has been started
	switch {
	case c.guard.Left(id, turn):
		if asks {
			return nil
		}
		// Even after a failure: the system may still be connecting when up has
		// stopped waiting. One that is off already makes down fail.
		if e := down(); err == nil {
			return e
		}
	case err != nil:
		c.guard.Failed(id, asks)
	}
	return err
}

// look is called with each new list, by one goroutine.
func (w *window) look(l vpn.List) {
	c := w.care
	for len(c.returning) > 0 {
		delete(c.busy, <-c.returning)
	}
	now := time.Now()
	seen, online := c.eyes.See(l, w.leftVPNs(), now)
	news, again := c.guard.Look(now, seen, online)
	states := c.guard.States()
	c.clock.Look(now, slices.ContainsFunc(l.VPNs, func(v vpn.VPN) bool {
		return v.Kind == "WireGuard" && (v.Quiet || states[v.ID].Silent != nil)
	}))
	for _, id := range again {
		if c.busy[id] {
			continue
		}
		c.busy[id] = true
		go func() {
			defer func() { c.returning <- id }()
			if err := c.bringBack(id, func() error { return vpn.Return(w.target.Exe, id) },
				func() error { return w.byUser(id, false, func() error { return vpn.Set(w.target.Exe, id, false) }) }); err != nil {
				log.Printf("turning a VPN on again: %v", err)
			}
		}()
	}
	if len(news) == 0 {
		return
	}
	var s engine.State
	if w.call("GET", "state", nil, &s) != nil || !s.Settings.Notify {
		return
	}
	for _, n := range news {
		w.notify(notifyText[s.Settings.Language][w.newsKey(n)], n.Name)
	}
}

// troubled reports whether a VPN has broken off or gone silent. Checks name
// some by their adapter.
func (w *window) troubled(net string) bool {
	states, l := w.care.guard.States(), w.vpns.Load()
	return l != nil && slices.ContainsFunc(l.VPNs, func(v vpn.VPN) bool {
		_, bad := states[v.ID]
		return bad && (v.ID == net || slices.Contains(v.Devs, strings.TrimPrefix(net, config.SystemPrefix)))
	})
}

// newsKey also says what a lost VPN means for the internet of the computer.
func (w *window) newsKey(n watch.News) string {
	key := "vpn_" + n.Kind
	if !n.Whole || n.Kind != "lost" && n.Kind != "stuck" {
		return key
	}
	if k := w.locked.Load(); k != nil && k.On && k.Error == "" && k.Open <= time.Now().Unix() {
		return key + "_closed"
	}
	return key + "_open"
}
