//go:build !headless

package main

import (
	"errors"
	"testing"
	"time"

	"network-mesh/internal/vpn"
	"network-mesh/internal/watch"
)

// The user may turn a VPN off while the program is turning it on again.
func TestBringBack(t *testing.T) {
	const id = "x:1"
	for name, c := range map[string]struct {
		before, during func(g *watch.Guard, now time.Time)
		fails          error
		up, down       int
	}{
		"nobody minds":      {up: 1},
		"left before":       {before: leave, up: 0},
		"left meanwhile":    {during: leave, up: 1, down: 1},
		"left, and failed":  {during: leave, fails: errors.New("no"), up: 1, down: 1},
		"left, never begun": {during: leave, fails: vpn.ErrAsks, up: 1},
		"left, but on again": {during: func(g *watch.Guard, now time.Time) {
			leave(g, now)
			g.Turned(id, true, now)
			g.Done(id, now)
		}, up: 1},
		"left, and seen on": {during: func(g *watch.Guard, now time.Time) {
			leave(g, now)
			for i := range 20 {
				g.Look(now.Add(time.Duration(i)*time.Second), []watch.Seen{{VPN: vpn.VPN{ID: id, On: true}, In: -1, Out: -1}}, true)
			}
		}, up: 1, down: 1},
	} {
		g := watch.New()
		g.Ended = func(string) vpn.End { return vpn.EndFault }
		g.CanReturn = func(string) bool { return true }
		now := time.Now()
		seen := []watch.Seen{{VPN: vpn.VPN{ID: id, On: true}, In: -1, Out: -1}}
		g.Look(now, seen, true)
		seen[0].On = false
		again := false
		for range 10 {
			now = now.Add(time.Second)
			_, ids := g.Look(now, seen, true)
			again = again || len(ids) > 0
		}
		if !again {
			t.Fatal("it is not turned on again")
		}
		if c.before != nil {
			c.before(g, now)
		}
		up, down := 0, 0
		(&care{guard: g}).bringBack(id, func() error {
			up++
			if c.during != nil {
				c.during(g, now)
			}
			return c.fails
		}, func() error { down++; return nil })
		if up != c.up || down != c.down {
			t.Errorf("%s: turned on %d times and off %d times, want %d and %d", name, up, down, c.up, c.down)
		}
	}
}

func leave(g *watch.Guard, now time.Time) {
	g.Turned("x:1", false, now)
	g.Done("x:1", now)
}
