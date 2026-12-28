// Package watch looks after the VPNs of the computer: it notices when one breaks
// off or goes silent, and says when to turn it on again. It only decides. What
// it knows comes from Look, so that tests need no VPN and no waiting.
package watch

import (
	"sync"
	"time"

	"network-mesh/internal/vpn"
)

const (
	// grace is how long a VPN may be away before the user hears of it. Most
	// interruptions are over by then.
	grace = 15 * time.Second
	// silence is how long nothing may come back. WireGuard answers everything
	// within 15 seconds, or tries a new handshake every 5.
	silence = time.Minute
	// steady is how long a VPN has to work before an interruption counts as a
	// new one.
	steady = time.Minute
	// slept is a pause between two looks that only a sleeping computer makes.
	slept = 45 * time.Second
	// gone is how long a VPN may be missing from the list. The system's part
	// that lists them could just be starting again.
	gone = time.Minute
	// fresh is how long after an action of the user a VPN may still change.
	fresh = 10 * time.Second
)

// pauses are those between the tries to turn a VPN on again. The last one is
// repeated: a server can be away for days.
var pauses = []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute}

// Seen is what is known about a VPN now.
type Seen struct {
	vpn.VPN
	// In and Out are the bytes that went through its adapter so far, or -1.
	In, Out int64
	// Mute means that its server does not answer although it did before.
	Mute bool
	// Whole means that it brings the whole internet.
	Whole bool
	// Leave means that the user does not want it to be turned on again.
	Leave bool
}

// News is something that the user should know about.
type News struct {
	ID, Name string
	// Kind is lost, back, silent, answers, login or stuck. Stuck is a VPN that
	// broke off and that only the user can turn on again.
	Kind  string
	Whole bool // lost, and it had brought the whole internet
}

// State is what the window shows about a VPN that is not as it should be.
type State struct {
	Lost   *time.Time `json:"lost,omitempty"`   // since when it is away
	Silent *time.Time `json:"silent,omitempty"` // since when nothing comes back
	Next   *time.Time `json:"next,omitempty"`   // the next try to turn it on
	Tries  int        `json:"tries,omitempty"`
	// Stuck means that it will not come back by itself.
	Stuck bool `json:"stuck,omitempty"`
}

type one struct {
	name    string
	wanted  bool // it was on, and nobody has turned it off since
	whole   bool
	busy    bool      // the user is changing it right now
	turns   int       // the actions of the user so far
	left    bool      // the last of them was to turn it off
	touched time.Time // the last action of the user
	seen    time.Time
	since   time.Time // on since
	lost    time.Time // away since
	counted time.Time // away since, without the time when the computer had no network
	next    time.Time
	tries   int
	tried   bool // since it broke off
	told    bool // the user knows that it is away
	owed    bool // the user knows of its silence before that
	refused bool // it cannot come back without a question
	stuck   bool // refused, or nobody may turn it on again
	in, out int64
	asked   time.Time // since when nothing has come back
	silent  bool      // the user knows that
}

// Guard remembers what was.
type Guard struct {
	mu     sync.Mutex
	vpns   map[string]*one
	looked time.Time
	// Ended tells why a VPN is off, and CanReturn whether it can come back
	// without a question.
	Ended     func(id string) vpn.End
	CanReturn func(id string) bool
}

// New makes a Guard for the VPNs of this computer.
func New() *Guard {
	return &Guard{vpns: map[string]*one{}, Ended: vpn.Ended, CanReturn: vpn.CanReturn}
}

// Turned says that the user is turning a VPN on or off, or changes it. Call it
// before that happens, and Done afterwards.
func (g *Guard) Turned(id string, on bool, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	o := g.vpns[id]
	if o == nil {
		o = &one{}
		g.vpns[id] = o
	}
	*o = one{name: o.name, turns: o.turns + 1, left: !on, busy: true, touched: now, seen: now, whole: o.whole, wanted: on && o.wanted && o.lost.IsZero()}
}

// Done says that what Turned has announced is over, whether it worked or not.
func (g *Guard) Done(id string, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if o := g.vpns[id]; o != nil {
		o.busy, o.touched, o.seen = false, now, now
	}
}

// Begin reports whether a VPN still has to be turned on again. That takes a
// while, so Left tells afterwards, with the same turn, whether the user has
// turned it off in the meantime.
func (g *Guard) Begin(id string) (turn int, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	o := g.vpns[id]
	if o == nil || !o.wanted || o.lost.IsZero() {
		return 0, false
	}
	return o.turns, true
}

// Left belongs to Begin.
func (g *Guard) Left(id string, turn int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	o := g.vpns[id]
	return o != nil && o.turns != turn && o.left
}

// Failed says that turning a VPN on again did not work.
func (g *Guard) Failed(id string, asks bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if o := g.vpns[id]; o != nil && !o.lost.IsZero() && asks {
		o.refused = true
	}
}

// Look takes the list as it was at the time now, and whether the computer has a
// network under its VPNs. It returns what to tell the user and which VPNs to
// turn on again.
func (g *Guard) Look(now time.Time, list []Seen, online bool) (news []News, again []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	woke := !g.looked.IsZero() && now.Sub(g.looked) > slept
	g.looked = now
	for _, v := range list {
		// What another program holds is its own matter.
		if v.Fixed {
			continue
		}
		o := g.vpns[v.ID]
		if o == nil {
			o = &one{}
			g.vpns[v.ID] = o
		}
		o.name, o.seen = v.Name, now
		if v.Trial > 0 || o.busy || !o.touched.IsZero() && now.Sub(o.touched) < fresh {
			// The list may be older than the last action, and a change of the
			// settings turns the VPN off for a moment.
			o.rest(v)
			o.wanted = o.wanted || v.On && v.Trial > 0
			continue
		}
		say := func(kind string) { news = append(news, News{v.ID, v.Name, kind, kind != "silent" && o.whole}) }
		if v.On && v.Starting {
			o.starting(now, online, say)
			continue
		}
		if v.On {
			o.whole = v.Whole
			o.on(v, now, online, woke, say)
			continue
		}
		o.owed = o.owed || o.silent
		o.asked, o.silent = time.Time{}, false
		if g.off(o, v, now, online, woke, say) {
			again = append(again, v.ID)
		}
	}
	for id, o := range g.vpns {
		if !o.busy && now.Sub(o.seen) > gone {
			delete(g.vpns, id)
		}
	}
	return news, again
}

// rest forgets the measurements, which begin anew.
func (o *one) rest(v Seen) {
	o.in, o.out, o.asked, o.silent = v.In, v.Out, time.Time{}, false
	o.lost, o.owed, o.told, o.refused, o.stuck, o.tried = time.Time{}, false, false, false, false, false
}

func (o *one) lose(now time.Time) {
	o.lost, o.counted = now, now
	o.next = now.Add(pauses[min(o.tries, len(pauses)-1)])
}

// starting is neither on nor off. What is known about a lost VPN stays, because
// it may fail again.
func (o *one) starting(now time.Time, online bool, say func(string)) {
	if !o.wanted {
		return
	}
	if o.lost.IsZero() { // it starts anew by itself
		o.lose(now)
	}
	switch {
	case o.told:
	case !online:
		o.counted = now
	case now.Sub(o.counted) >= grace:
		o.told = true
		say("lost")
	}
}

func (o *one) on(v Seen, now time.Time, online, woke bool, say func(string)) {
	if !o.lost.IsZero() || !o.wanted {
		if o.told || o.owed {
			say("back")
		}
		o.rest(v)
		o.wanted, o.since = true, now
		return
	}
	if now.Sub(o.since) > steady {
		o.tries = 0
	}
	heard := v.In < 0 || v.In != o.in && !v.Mute // a smaller number is a new adapter
	sent := v.Out > o.out
	o.in, o.out = v.In, v.Out
	switch {
	case heard:
		if o.silent {
			say("answers")
		}
		o.asked, o.silent = time.Time{}, false
	case !online || woke:
		o.asked = time.Time{} // nobody can answer
	case o.asked.IsZero() && (v.Mute || v.Kind == "WireGuard" && sent):
		o.asked = now
	case !o.asked.IsZero() && !o.silent && now.Sub(o.asked) >= silence && (v.Mute || sent):
		o.silent = true
		say("silent")
	}
}

func (g *Guard) off(o *one, v Seen, now time.Time, online, woke bool, say func(string)) (again bool) {
	if !o.wanted {
		return false
	}
	end := g.Ended(v.ID)
	switch {
	case o.tried && (end == vpn.EndGone || end == vpn.EndUnknown):
		end = vpn.EndFault // that comes from the try, under way or failed
	case end == vpn.EndGone:
		end = vpn.EndUser
	}
	if end == vpn.EndUser && v.Wait == "" && v.Asks == nil && !v.Login {
		o.rest(v)
		o.wanted, o.tries = false, 0
		return false
	}
	if o.lost.IsZero() {
		o.lose(now)
	}
	if !online || woke {
		// Without a network nothing can work, and it is no news either. Once it
		// is back, the VPN gets its chance at once.
		if !o.told {
			o.counted = now
		}
		o.tries, o.next = 0, now.Add(pauses[0])
		return false
	}
	was := o.stuck
	o.stuck = false
	switch {
	case o.refused || v.Asks != nil || end == vpn.EndLogin || v.Login:
		o.stuck = true
		if !o.refused || !was {
			o.told = true
			say("login")
		}
		o.refused = true
		return false
	case v.Wait != "": // it tries by itself
		o.next = time.Time{}
	case v.Leave || end != vpn.EndFault || !g.CanReturn(v.ID):
		o.stuck = true
	case !now.Before(o.next):
		o.tries++
		o.next = now.Add(pauses[min(o.tries, len(pauses)-1)])
		o.tried, again = true, true
	}
	if !o.told && now.Sub(o.counted) >= grace {
		o.told = true
		if o.stuck {
			say("stuck")
		} else {
			say("lost")
		}
	}
	return again
}

// Returning reports whether a VPN is on its way back, so that it is worth
// looking more often.
func (g *Guard) Returning() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, o := range g.vpns {
		if o.wanted && !o.lost.IsZero() && !o.stuck && o.tries < 4 {
			return true
		}
	}
	return false
}

// States returns the VPNs that are not as they should be.
func (g *Guard) States() map[string]State {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := map[string]State{}
	at := func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	for id, o := range g.vpns {
		switch {
		case o.wanted && !o.lost.IsZero():
			s := State{Lost: at(o.lost), Tries: o.tries, Stuck: o.stuck}
			if !o.stuck {
				s.Next = at(o.next)
			}
			out[id] = s
		case o.silent:
			out[id] = State{Silent: at(o.asked)}
		}
	}
	return out
}
