package watch

import (
	"encoding/json"
	"os"
	"sync"
	"time"

	"network-mesh/internal/config"
)

const (
	// drift is how far a clock may be set back without anybody noticing.
	drift = 2 * time.Minute
	// noted is how often the time is written down.
	noted = 5 * time.Minute
	// readAgain is how often the system is asked about its earlier starts.
	readAgain = 10 * time.Minute
)

// Clock notices that the clock of the computer was ahead before. A WireGuard
// server keeps the time of the last handshake with each computer and drops all
// that are older, without a word. So after the clock has been put right, the
// server stays silent until the time that it has seen comes again, or until its
// WireGuard is started anew.
type Clock struct {
	// Path is the file with the latest time that was seen.
	Path string
	// Starts returns the latest time in the system's own records, which also
	// know what the clock showed before this program ran.
	Starts func() time.Time

	mu     sync.Mutex
	latest time.Time
	saved  time.Time
	read   time.Time
}

// Look takes the time now, and whether a WireGuard server is silent. Only then
// the system's records matter.
func (c *Clock) Look(now time.Time, silent bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now = now.Round(0) // the time on the wall, not since the start
	if c.latest.IsZero() {
		if b, err := os.ReadFile(c.Path); err == nil {
			json.Unmarshal(b, &c.latest)
		}
		c.saved = c.latest
	}
	if away := now.Sub(c.read); silent && c.Starts != nil && (away < 0 || away >= readAgain) {
		c.read = now
		if t := c.Starts(); t.After(c.latest) {
			c.latest = t
		}
	}
	if now.After(c.latest) {
		c.latest = now
	}
	// The first look after the clock was put back saves what it showed before.
	if back := c.latest.Sub(now) > drift; c.latest.Sub(c.saved) >= noted || back && c.latest.After(c.saved) {
		if b, err := json.Marshal(c.latest); err == nil && config.WriteFile(c.Path, b) == nil {
			c.saved = c.latest
		}
	}
}

// Ahead returns the latest time that the clock has shown if it has been put
// back since, or nil.
func (c *Clock) Ahead(now time.Time) *time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.latest.Sub(now.Round(0)) <= drift {
		return nil
	}
	t := c.latest
	return &t
}
