package watch

import (
	"path/filepath"
	"testing"
	"time"
)

func TestClock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clock.json")
	at := time.Unix(1700000000, 0)
	ahead := at.Add(2 * time.Hour)
	c := &Clock{Path: path}
	check := func(now time.Time, want *time.Time) {
		t.Helper()
		if got := c.Ahead(now); (got == nil) != (want == nil) || got != nil && !got.Equal(*want) {
			t.Errorf("at %v: got %v, want %v", now, got, want)
		}
	}
	c.Look(at, false)
	check(at, nil)
	c.Look(ahead, false)
	check(ahead, nil)
	c.Look(ahead.Add(time.Minute), false) // not written down yet
	ahead = ahead.Add(time.Minute)
	c.Look(at.Add(5*time.Second), false) // put right
	check(at.Add(5*time.Second), &ahead)

	c = &Clock{Path: path} // after a restart
	c.Look(at.Add(time.Hour), false)
	check(at.Add(time.Hour), &ahead)
	c.Look(ahead.Add(time.Second), false) // the time has come again
	check(ahead.Add(time.Second), nil)

	// A clock that was put back a little is no reason for anything.
	c.Look(ahead.Add(-time.Minute), false)
	check(ahead.Add(-time.Minute), nil)

	// What the system knows is asked for only when a server is silent.
	asked := 0
	c = &Clock{Path: filepath.Join(t.TempDir(), "clock.json"), Starts: func() time.Time { asked++; return ahead }}
	c.Look(at, false)
	check(at, nil)
	for i := range 5 {
		c.Look(at.Add(time.Duration(i)*5*time.Second), true)
	}
	check(at, &ahead)
	if asked != 1 {
		t.Errorf("asked %d times", asked)
	}
}
