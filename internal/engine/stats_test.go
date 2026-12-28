package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"network-mesh/internal/config"
)

func TestStats(t *testing.T) {
	dir := t.TempDir()
	s := loadStats(dir)
	now := time.Date(2026, 12, 24, 23, 58, 0, 0, time.Local)
	node, again := new(int), new(int)
	step := func(src any, in, out int64) {
		s.record(now, map[string]reading{
			"n:w": {src: src, in: in, out: out, at: now},
			"i:e": {src: "adapter", in: in + 1e9, out: out, at: now, old: true, name: "e"},
		})
		now = now.Add(2 * time.Second)
	}
	check := func(what, period string, wantNet, wantAdapter int64) {
		t.Helper()
		sums := map[string]int64{}
		for _, r := range s.report(now, period, "n:w", nil, &Manager{}).Rows {
			sums[r.ID] = r.SumIn
		}
		if sums["n:w"] != wantNet || sums["i:e"] != wantAdapter {
			t.Errorf("%s, %s: %v", what, period, sums)
		}
	}
	step(node, 100, 0) // all of it is new, but the adapter counted before
	step(node, 300, 50)
	check("start", "hour", 300, 200)
	step(again, 40, 0) // a new connection starts from zero, as does the adapter
	check("restart", "hour", 340, 240+1e9)
	if r := s.report(now, "live", "n:w", nil, &Manager{}).Rows[1]; r.In != 20 || len(r.Points) != 2 || r.Points[0][1] != 100 {
		t.Errorf("speed: %+v", r)
	}

	// The next day the same traffic is in another part, and later it is gone.
	s.save(now, func(string) bool { return true })
	s = loadStats(dir)
	now = now.Add(10 * time.Hour)
	step(node, 1000, 0)
	check("after a restart", "hour", 1000, 0)
	check("after a restart", "day", 1340, 240+1e9)
	month := s.report(now, "month", "n:w", nil, &Manager{})
	if month.Since != time.Date(2026, 12, 24, 23, 58, 0, 0, time.Local).UnixMilli() {
		t.Errorf("since %d", month.Since)
	}
	p := month.Rows[1].Points
	if len(p) != 30 || p[28][1] != 340 || p[29][1] != 1000 || p[28][3] == 0 || p[27][3] != 0 {
		t.Errorf("days: %v", p[27:])
	}
	now = now.AddDate(0, 0, 31)
	s.record(now, nil)
	check("a month later", "month", 0, 0)
	s.save(now, func(key string) bool { return key != "n:w" })
	if s = loadStats(dir); len(s.series) != 1 {
		t.Errorf("not cleaned up: %v", s.series)
	}
}

func TestStatsOfNetworks(t *testing.T) {
	l := newLab(t)
	dir := t.TempDir()
	m := newManager(t, l, dir)
	update(t, m, func(c *config.Config) {
		c.Bridges = []config.Bridge{{ID: "b", Kind: config.BridgePort, From: "w", To: "h", Proto: "tcp", ListenPort: 9000, TargetHost: "nas.home-net.ts.net", TargetPort: 9000, Enabled: true}}
	})
	waitOn(t, m, 2, "w", "h")
	ln, err := l.homePC.Listen("tcp", ":9000")
	if err != nil {
		t.Fatal(err)
	}
	const size = 3 << 20
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				c.Write(make([]byte, size))
			}()
		}
	}()
	get := func(c net.Conn, err error) error {
		if err != nil {
			return err
		}
		defer c.Close()
		if n, _ := io.Copy(io.Discard, c); n != size {
			return fmt.Errorf("got %d bytes", n)
		}
		return nil
	}
	eventually(t, "a download", func() error { return get(m.Dial(t.Context(), "tcp", "nas:9000")) })
	eventually(t, "a download through the bridge", func() error {
		return get(l.workServer.Dial(t.Context(), "tcp", "many-w:9000"))
	})
	row := func(s Stats, id string) (r StatRow) {
		for _, x := range s.Rows {
			if x.ID == id {
				r = x
			}
		}
		return r
	}
	near := func(got, want int64) bool { return got >= want && got < want+want/5 }
	eventually(t, "statistics", func() error {
		s := m.Stats("hour", "n:h", nil)
		home, work, bridge := row(s, "n:h"), row(s, "n:w"), row(s, "b:b")
		if !near(home.SumIn, 2*size) || !near(work.SumOut, size) || bridge.SumIn != size || bridge.SumOut != 0 {
			return fmt.Errorf("home %d in, work %d out, bridge %d in %d out", home.SumIn, work.SumOut, bridge.SumIn, bridge.SumOut)
		}
		// The device that sent it, with the way to it.
		if d := s.Devices[0]; d.Name != "nas" || d.SumIn != home.SumIn || d.Path != "direct" || d.IP == "" {
			return fmt.Errorf("%+v", s.Devices)
		}
		return nil
	})

	// What is shown as saved is the file itself.
	kept, err := m.SavedStats()
	if err != nil {
		t.Fatal(err)
	}
	var series map[string]*series
	if file, err := os.ReadFile(kept.Path); err != nil || !bytes.Equal(file, kept.Series) || kept.Size != len(file) {
		t.Errorf("not the file: %v, %s", err, kept.Series)
	} else if err := json.Unmarshal(kept.Series, &series); err != nil || series["n:h"] == nil || series["n:h"].Past[byDay][0][1] < 2*size {
		t.Errorf("%v: %s", err, kept.Series)
	}

	// It survives turning the network off and on, and a restart of the program.
	before := row(m.Stats("day", "", nil), "n:h").SumIn
	for _, on := range []bool{false, true} {
		update(t, m, func(c *config.Config) { c.Profile("h").Enabled = on })
		time.Sleep(3 * time.Second)
	}
	waitOn(t, m, 2, "h")
	if got := row(m.Stats("day", "", nil), "n:h").SumIn; !near(got, before) {
		t.Errorf("after turning off and on: %d, before %d", got, before)
	}
	m.Close()
	saved := loadStats(dir)
	if got := row(saved.report(time.Now(), "month", "", nil, m), "n:h").SumIn; !near(got, before) {
		t.Errorf("saved: %d", got)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(m) > 0 {
		t.Error(m)
	}
}
