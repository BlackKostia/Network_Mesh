package engine

import (
	"cmp"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"network-mesh/internal/config"
	"network-mesh/internal/netsetup"
)

const (
	statsTick = 2 * time.Second
	statsLive = 5 * time.Minute
	statsSave = 5 * time.Minute
)

// The history has three levels of detail. Each traffic sample is added to all
// of them, so that no level depends on another one.
const (
	byMinute = iota // one hour
	byHour          // one day
	byDay           // 30 days
	levels
)

// slots returns the starts of the last n parts of a level, the current one
// last. Days are those of the calendar here.
func slots(level int, now time.Time) []int64 {
	n := [levels]int{60, 24, 30}[level]
	out := make([]int64, n)
	for i := range out {
		back := n - 1 - i
		switch level {
		case byMinute:
			out[i] = now.Truncate(time.Minute).Unix() - int64(back)*60
		case byHour:
			out[i] = now.Truncate(time.Hour).Unix() - int64(back)*3600
		case byDay:
			y, m, d := now.Date()
			out[i] = time.Date(y, m, d-back, 0, 0, 0, 0, now.Location()).Unix()
		}
	}
	return out
}

// bucket is the traffic of one part: its start, bytes in and bytes out.
type bucket [3]int64

// rate is the speed at one moment in bytes per second.
type rate struct {
	at      time.Time
	in, out float64
}

// series is the history of one network, device, bridge or adapter.
type series struct {
	Name string           `json:"name,omitempty"`
	Kind string           `json:"kind,omitempty"`
	VPN  string           `json:"vpn,omitempty"` // whose adapter it was last
	Past [levels][]bucket `json:"past"`
	From int64            `json:"from,omitempty"` // when measuring began, only of the series ""

	live []rate
	last reading
	seen bool // in the latest sample
}

// reading is what a counter shows. The counter starts at zero with src, unless
// it is older than this program.
type reading struct {
	src     any
	in, out int64
	at      time.Time
	old     bool // it may have counted before this program looked
	name    string
	kind    string
	noLive  bool // devices are many, so they have no chart
}

// stats measures traffic. The series "" counts how long the program has
// measured, in seconds, so that a gap does not look like silence.
type stats struct {
	mu     sync.Mutex
	path   string
	series map[string]*series
	last   time.Time
	saved  time.Time
}

func loadStats(dir string) *stats {
	s := &stats{path: filepath.Join(dir, "stats.json"), saved: time.Now()}
	if b, err := os.ReadFile(s.path); err == nil && json.Unmarshal(b, &s.series) != nil {
		s.series = nil
	}
	if s.series == nil {
		s.series = map[string]*series{}
	}
	for k, x := range s.series {
		if x == nil {
			delete(s.series, k)
		}
	}
	return s
}

// add puts traffic into the current part of every level.
func (x *series) add(now time.Time, in, out int64) {
	for level := range x.Past {
		t := slots(level, now)
		start, list := t[len(t)-1], x.Past[level]
		// After the clock was set back, the newest part takes everything.
		if n := len(list); n > 0 && list[n-1][0] >= start {
			list[n-1][1] += in
			list[n-1][2] += out
			continue
		}
		list = append(list, bucket{start, in, out})
		if i := slices.IndexFunc(list, func(b bucket) bool { return b[0] >= t[0] }); i > 0 {
			list = slices.Delete(list, 0, i)
		}
		x.Past[level] = list
	}
}

// take compares a reading with the previous one.
func (x *series) take(r reading) (in, out int64) {
	prev := x.last
	if prev.src != r.src {
		prev = reading{at: prev.at}
		if r.old {
			prev = r
		}
	}
	in, out = r.in-prev.in, r.out-prev.out
	if in < 0 || out < 0 { // the counter has started again
		in, out = r.in, r.out
	}
	return in, out
}

// record takes one sample of all counters.
func (s *stats) record(now time.Time, all map[string]reading) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.series {
		x.seen = false
	}
	for key, r := range all {
		x := s.series[key]
		if x == nil {
			x = &series{}
			s.series[key] = x
		}
		x.seen = true
		x.Name, x.Kind = cmp.Or(r.name, x.Name), r.kind
		if !x.last.at.IsZero() && x.last.src == r.src && !r.at.After(x.last.at) {
			// The counter was not read again. Its speed still holds.
			if n := len(x.live); n > 0 && now.Sub(r.at) < 4*statsTick {
				x.show(rate{now, x.live[n-1].in, x.live[n-1].out}, r.noLive)
			}
			continue
		}
		in, out := x.take(r)
		if in != 0 || out != 0 {
			x.add(now, in, out)
		}
		if d := r.at.Sub(x.last.at).Seconds(); !x.last.at.IsZero() && d > 0 {
			x.show(rate{now, float64(in) / d, float64(out) / d}, r.noLive)
		}
		x.last = r
	}
	// Time that the computer slept does not count.
	if d := now.Sub(s.last); !s.last.IsZero() && d > 0 {
		run := s.series[""]
		if run == nil {
			run = &series{From: s.last.Unix()}
			s.series[""] = run
		}
		run.add(now, int64(min(d, 2*statsTick).Milliseconds()), 0)
	}
	s.last = now
}

func (x *series) show(r rate, only bool) {
	if only {
		x.live = append(x.live[:0], r)
		return
	}
	x.live = append(x.live, r)
	if i := slices.IndexFunc(x.live, func(o rate) bool { return r.at.Sub(o.at) <= statsLive }); i > 0 {
		x.live = slices.Delete(x.live, 0, i)
	}
}

// speed is the current speed of what the latest sample has seen.
func (x *series) speed() (in, out float64) {
	if n := len(x.live); x.seen && n > 0 {
		return x.live[n-1].in, x.live[n-1].out
	}
	return 0, 0
}

// save writes the history, without what is too old or belongs to something
// that keep does not know any more.
func (s *stats) save(now time.Time, keep func(key string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saved = now
	for key, x := range s.series {
		empty := true
		for level := range x.Past {
			first := slots(level, now)[0]
			x.Past[level] = slices.DeleteFunc(x.Past[level], func(b bucket) bool { return b[0] < first })
			empty = empty && len(x.Past[level]) == 0
		}
		if empty && !x.seen || !keep(key) {
			delete(s.series, key)
		}
	}
	text, err := json.Marshal(s.series)
	if err != nil {
		return
	}
	tmp := s.path + ".tmp"
	if os.WriteFile(tmp, text, 0o600) == nil {
		os.Rename(tmp, s.path)
	}
}

// statsKeep reports whether a series still belongs to something.
func statsKeep(cfg config.Config) func(key string) bool {
	return func(key string) bool {
		kind, id, _ := strings.Cut(key, ":")
		switch kind {
		case "n", "d":
			id, _, _ = strings.Cut(id, "/")
			return cfg.Profile(id) != nil
		case "b":
			return slices.ContainsFunc(cfg.Bridges, func(b config.Bridge) bool { return b.ID == id })
		case "f":
			return slices.ContainsFunc(cfg.Forwards, func(f config.Forward) bool { return f.ID == id })
		}
		return true
	}
}

// readings collects the counters: "n:<network>", "d:<network>/<device>",
// "b:<bridge>", "f:<local port>" and "i:<adapter>".
func (m *Manager) readings(now time.Time) map[string]reading {
	all := map[string]reading{}
	for _, a := range adapterCounters() {
		all["i:"+a.name] = reading{src: "adapter", in: a.in, out: a.out, at: now, old: true, name: a.name, kind: a.kind}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, c := range m.conns {
		c.mu.Lock()
		st, at := c.status, c.statusAt
		c.mu.Unlock()
		if _, ok := c.running(); !ok || st == nil {
			continue
		}
		// A device's counter starts again when its connection does, so the
		// network's own has to be the sum of what was added.
		if c.moved == nil {
			c.moved = map[string][2]int64{}
		}
		for _, p := range st.Peer {
			node := string(p.ID)
			was, in, out := c.moved[node], p.RxBytes, p.TxBytes
			if in >= was[0] && out >= was[1] {
				in, out = in-was[0], out-was[1]
			}
			c.in, c.out = c.in+in, c.out+out
			c.moved[node] = [2]int64{p.RxBytes, p.TxBytes}
			if p.RxBytes == 0 && p.TxBytes == 0 && was == [2]int64{} {
				continue // never used
			}
			all["d:"+id+"/"+node] = reading{src: c, in: p.RxBytes, out: p.TxBytes, at: at, name: peerOf(st, p).Name, noLive: true}
		}
		all["n:"+id] = reading{src: c, in: c.in, out: c.out, at: at}
	}
	for key, l := range m.links {
		if key != "all" {
			all[key] = reading{src: l.cnt, in: l.cnt.toPeer.Load(), out: l.cnt.toTarget.Load(), at: now}
		}
	}
	return all
}

func (m *Manager) measure() {
	defer close(m.measured)
	tick := time.NewTicker(statsTick)
	defer tick.Stop()
	for {
		now := time.Now()
		m.stats.record(now, m.readings(now))
		if now.Sub(m.stats.saved) >= statsSave {
			m.stats.save(now, statsKeep(m.Config()))
		}
		select {
		case <-m.ctx.Done():
			m.stats.save(time.Now(), statsKeep(m.Config()))
			return
		case <-tick.C:
		}
	}
}

// StatPoint is the traffic of one moment or part of the period: its start in
// milliseconds, bytes in, bytes out, and the seconds that were measured. The
// live period has bytes per second.
type StatPoint [4]float64

// StatRow is the traffic of one network, bridge or adapter.
type StatRow struct {
	ID     string      `json:"id"`
	Name   string      `json:"name"`
	Kind   string      `json:"kind,omitempty"`
	Up     bool        `json:"up"`
	In     float64     `json:"in"` // now, bytes per second
	Out    float64     `json:"out"`
	SumIn  int64       `json:"sumIn"` // in the period
	SumOut int64       `json:"sumOut"`
	Points []StatPoint `json:"points"`
}

// StatDevice is a device with its part of a network's traffic.
type StatDevice struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	IP     string  `json:"ip,omitempty"` // empty if the device is not in the network any more
	Online bool    `json:"online"`
	Path   string  `json:"path,omitempty"` // direct or relay, while there is a connection
	Via    string  `json:"via,omitempty"`
	In     float64 `json:"in"`
	Out    float64 `json:"out"`
	SumIn  int64   `json:"sumIn"`
	SumOut int64   `json:"sumOut"`
}

// Stats is what the statistics page shows.
type Stats struct {
	Period  string       `json:"period"`
	From    int64        `json:"from"` // in milliseconds
	To      int64        `json:"to"`
	Since   int64        `json:"since"` // when the oldest data begins
	Rows    []StatRow    `json:"rows"`
	Devices []StatDevice `json:"devices"` // of the chosen network
}

// Stats returns the traffic of a period: live, hour, day or month. id is the
// row whose points and devices are wanted. names are better names for adapters.
func (m *Manager) Stats(period, id string, names map[string]string) Stats {
	return m.stats.report(time.Now(), period, id, names, m)
}

func (s *stats) report(now time.Time, period, id string, names map[string]string, m *Manager) Stats {
	level := map[string]int{"hour": byMinute, "day": byHour, "month": byDay}[period]
	parts := slots(level, now)
	out := Stats{Period: period, From: parts[0] * 1000, To: now.UnixMilli(), Rows: []StatRow{}, Devices: []StatDevice{}}
	if period == "live" {
		parts = parts[len(parts)-int(statsLive/time.Minute):]
		out.From = now.Add(-statsLive).UnixMilli()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	run := map[int64]int64{}
	if x := s.series[""]; x != nil {
		out.Since = max(x.From, slots(byDay, now)[0]) * 1000 // older data is gone
		for _, b := range x.Past[level] {
			run[b[0]] = b[1]
		}
	}
	sum := func(x *series) (in, out int64) {
		for _, b := range x.Past[level] {
			if b[0] >= parts[0] {
				in, out = in+b[1], out+b[2]
			}
		}
		return
	}
	for key, x := range s.series {
		kind, name, _ := strings.Cut(key, ":")
		if key == "" || kind == "d" {
			continue
		}
		if kind == "i" && x.seen && len(names) > 0 {
			x.VPN = names[name] // stays when the adapter is gone
		}
		r := StatRow{ID: key, Name: cmp.Or(x.VPN, x.Name), Kind: x.Kind, Up: x.seen, Points: []StatPoint{}}
		r.In, r.Out = x.speed()
		r.SumIn, r.SumOut = sum(x)
		if key == id {
			r.Points = x.points(period, level, parts, run)
		}
		out.Rows = append(out.Rows, r)
	}
	slices.SortFunc(out.Rows, func(a, b StatRow) int { return cmp.Compare(a.ID, b.ID) })
	if net, ok := strings.CutPrefix(id, "n:"); ok {
		for key, x := range s.series {
			if node, ok := strings.CutPrefix(key, "d:"+net+"/"); ok {
				d := StatDevice{ID: node, Name: x.Name}
				d.In, d.Out = x.speed()
				d.SumIn, d.SumOut = sum(x)
				out.Devices = append(out.Devices, d)
			}
		}
		if c := m.conn(net); c != nil {
			out.Devices = withPaths(c, out.Devices)
		}
		out.Devices = slices.DeleteFunc(out.Devices, func(d StatDevice) bool { return !d.Online && d.SumIn+d.SumOut == 0 })
		slices.SortFunc(out.Devices, func(a, b StatDevice) int {
			return cmp.Or(cmp.Compare(b.SumIn+b.SumOut, a.SumIn+a.SumOut), cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
		})
	}
	return out
}

func (x *series) points(period string, level int, parts []int64, run map[int64]int64) []StatPoint {
	out := []StatPoint{}
	if period == "live" {
		for _, r := range x.live {
			out = append(out, StatPoint{float64(r.at.UnixMilli()), math.Round(r.in), math.Round(r.out), 1})
		}
		return out
	}
	have := map[int64]bucket{}
	for _, b := range x.Past[level] {
		have[b[0]] = b
	}
	for _, t := range parts {
		b := have[t]
		out = append(out, StatPoint{float64(t * 1000), float64(b[1]), float64(b[2]), float64(run[t]) / 1000})
	}
	return out
}

// withPaths adds the devices without traffic, and how each one is reached.
func withPaths(c *conn, list []StatDevice) []StatDevice {
	st, ok := c.running()
	if !ok {
		return list
	}
	for _, p := range st.Peer {
		if p.ShareeNode || len(p.TailscaleIPs) == 0 {
			continue
		}
		i := slices.IndexFunc(list, func(d StatDevice) bool { return d.ID == string(p.ID) })
		if i < 0 {
			i = len(list)
			list = append(list, StatDevice{ID: string(p.ID), Name: peerOf(st, p).Name})
		}
		d := &list[i]
		d.IP, d.Online = p.TailscaleIPs[0].String(), p.Online
		// Without recent packets nobody knows the way.
		if p.Active {
			switch {
			case p.CurAddr != "":
				d.Path = "direct"
			case p.PeerRelay != "":
				d.Path, d.Via = "relay", p.PeerRelay
			case p.Relay != "":
				d.Path, d.Via = "relay", p.Relay
			}
		}
	}
	return list
}

// ClearStats forgets all traffic up to now.
func (m *Manager) ClearStats() {
	m.stats.mu.Lock()
	for key, x := range m.stats.series {
		if !x.seen { // also the time that was measured
			delete(m.stats.series, key)
			continue
		}
		x.Past, x.live = [levels][]bucket{}, nil
	}
	m.stats.mu.Unlock()
	m.stats.save(time.Now(), statsKeep(m.Config()))
}

// SavedStats is the file with the history, as it is on the disk.
type SavedStats struct {
	Path   string          `json:"path"`
	Size   int             `json:"size"`
	Series json.RawMessage `json:"series"` // by the keys of readings, "" is the time that was measured
}

// SavedStats writes the history and reads it back, so that people see what is
// kept about them and not what the program thinks it keeps.
func (m *Manager) SavedStats() (SavedStats, error) {
	m.stats.save(time.Now(), statsKeep(m.Config()))
	b, err := os.ReadFile(m.stats.path)
	if err != nil {
		return SavedStats{}, err
	}
	return SavedStats{Path: m.stats.path, Size: len(b), Series: b}, nil
}

// speedOf is the current speed of a network, rounded so that the state does not
// change all the time.
func (s *stats) speedOf(id string) (in, out int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.series[id]
	if x == nil {
		return 0, 0
	}
	a, b := x.speed()
	return roughly(a), roughly(b)
}

func roughly(v float64) int64 {
	if v < 1000 {
		return 0
	}
	unit := math.Pow(10, math.Floor(math.Log10(v))-1)
	return int64(math.Round(v/unit) * unit)
}

// adapterCounter is the traffic of a network adapter since it exists.
type adapterCounter struct {
	name, kind string // kind is vpn or empty
	in, out    int64
}

// adapterCounters reads the adapters that have an address.
func adapterCounters() []adapterCounter {
	var names []string
	for _, a := range systemAddrs() {
		if !slices.Contains(names, a.iface) {
			names = append(names, a.iface)
		}
	}
	var out []adapterCounter
	for _, a := range netsetup.Counters(names) {
		kind := ""
		if a.Tunnel {
			kind = "vpn"
		}
		out = append(out, adapterCounter{a.Name, kind, a.In, a.Out})
	}
	return out
}
