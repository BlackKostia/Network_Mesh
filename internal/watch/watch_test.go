package watch

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"network-mesh/internal/ovpn"
	"network-mesh/internal/vpn"
)

// desk is a computer with one VPN and a clock.
type desk struct {
	*Guard
	t      *testing.T
	now    time.Time
	v      Seen
	online bool
	end    vpn.End
	can    bool
	log    []string // "<seconds> <what>"
	start  time.Time
}

func newDesk(t *testing.T) *desk {
	d := &desk{Guard: New(), t: t, now: time.Unix(1e9, 0), online: true, end: vpn.EndFault, can: true}
	d.start = d.now
	d.Ended = func(string) vpn.End { return d.end }
	d.CanReturn = func(string) bool { return d.can }
	d.v = Seen{VPN: vpn.VPN{ID: "x:1", Name: "work", Kind: "WireGuard", On: true}}
	d.run(100)
	d.want()
	d.start = d.now
	return d
}

// run lets time pass, with a look each second. Traffic is healthy unless a test
// changes that.
func (d *desk) run(seconds int) {
	for range seconds {
		d.now = d.now.Add(time.Second)
		if d.v.On && !d.v.Mute {
			d.v.In, d.v.Out = d.v.In+1, d.v.Out+1
		}
		d.look()
	}
}

func (d *desk) look() {
	news, again := d.Look(d.now, []Seen{d.v}, d.online)
	at := int(d.now.Sub(d.start).Seconds())
	for _, n := range news {
		s := fmt.Sprint(at, " ", n.Kind)
		if n.Whole {
			s += " whole"
		}
		d.log = append(d.log, s)
	}
	for range again {
		d.log = append(d.log, fmt.Sprint(at, " up"))
	}
}

func (d *desk) want(l ...string) {
	d.t.Helper()
	if !slices.Equal(d.log, l) {
		d.t.Errorf("got  %s\nwant %s", strings.Join(d.log, ", "), strings.Join(l, ", "))
	}
	d.log = nil
}

func TestReturns(t *testing.T) {
	d := newDesk(t)
	d.v.On, d.v.Whole = false, false
	d.run(200)
	// Away since second 1, then ever longer pauses.
	d.want("3 up", "8 up", "16 lost", "23 up", "53 up", "113 up")
	if s := d.States()["x:1"]; s.Lost == nil || s.Next == nil || s.Tries != 5 || s.Stuck {
		t.Errorf("%+v", s)
	}
	d.v.On = true
	d.run(1)
	d.want("201 back")
	if len(d.States()) != 0 {
		t.Error(d.States())
	}
	// It breaks off again at once: the pauses go on where they were.
	d.v.On = false
	d.run(100)
	d.want("217 lost")
	d.v.On = true
	d.run(70)
	d.want("302 back")
	d.v.On = false
	d.run(5)
	d.want("374 up")
}

func TestShortBreakIsNoNews(t *testing.T) {
	d := newDesk(t)
	d.v.On = false
	d.run(10)
	d.v.On = true
	d.run(100)
	d.want("3 up", "8 up")
}

func TestWholeInternet(t *testing.T) {
	d := newDesk(t)
	d.v.Whole = true
	d.run(1)
	d.v.On, d.v.Whole, d.v.Leave = false, false, true
	d.run(30)
	d.want("17 stuck whole")
	d.v.Leave = false // the user has changed their mind
	d.run(1)
	d.want("32 up")
}

func TestTurnedOffByUser(t *testing.T) {
	d := newDesk(t)
	d.v.On, d.end = false, vpn.EndUser // in another program
	d.run(100)
	d.want()
	d.v.On = true
	d.run(100)
	// Here, where the system does not tell why. Turning it off takes long.
	d.end = vpn.EndUnknown
	d.Turned("x:1", false, d.now)
	d.run(40)
	d.v.On = false
	d.run(5)
	d.Done("x:1", d.now)
	d.run(100)
	d.want()
	// Turning on does not work: the user sees that anyway.
	d.Turned("x:1", true, d.now)
	d.Done("x:1", d.now)
	d.run(100)
	d.want()
}

func TestUserSavesSettings(t *testing.T) {
	d := newDesk(t)
	d.Turned("x:1", true, d.now)
	d.v.On = false
	d.run(3)
	d.Done("x:1", d.now)
	d.v.On = true
	d.run(100)
	d.want()
	d.v.On = false
	d.run(3)
	d.want("106 up")
}

func TestUnknownReasonIsOnlyTold(t *testing.T) {
	d := newDesk(t)
	d.v.On, d.end = false, vpn.EndUnknown
	d.run(400)
	d.want("16 stuck")
	if s := d.States()["x:1"]; !s.Stuck || s.Next != nil {
		t.Errorf("%+v", s)
	}
}

func TestLogin(t *testing.T) {
	d := newDesk(t)
	d.v.On = false
	d.run(4)
	d.Failed("x:1", true)
	d.run(300)
	d.want("3 up", "5 login")
	d = newDesk(t)
	d.v.On, d.v.Wait, d.end = false, "WAIT", vpn.EndUnknown // OpenVPN of our own tries by itself
	d.run(20)
	d.want("16 lost")
	d.v.Asks = &ovpn.Question{}
	d.run(300)
	d.want("21 login")
}

func TestNoNetwork(t *testing.T) {
	d := newDesk(t)
	d.v.On, d.online = false, false
	d.run(1000)
	d.want()
	d.online = true
	d.run(4)
	d.want("1002 up")
	d.v.On = true
	d.run(1)
	d.want()
}

func TestSleep(t *testing.T) {
	d := newDesk(t)
	d.now = d.now.Add(time.Hour)
	d.v.On = false
	d.run(3)
	d.want("3603 up")
	d.v.On = true
	d.run(100)
	d.v.Mute = true // no answer right after sleep is no news
	d.run(30)
	d.now = d.now.Add(time.Hour)
	d.run(50)
	d.want()
}

func TestSilence(t *testing.T) {
	d := newDesk(t)
	for range 100 { // only sends
		d.v.Out++
		d.now = d.now.Add(time.Second)
		d.look()
	}
	d.want("61 silent")
	if s := d.States()["x:1"]; s.Silent == nil {
		t.Errorf("%+v", s)
	}
	d.run(1)
	d.want("101 answers")
	for range 300 { // nothing at all: nobody uses it
		d.now = d.now.Add(time.Second)
		d.look()
	}
	d.want()
	d.v.Kind, d.v.Mute = "OpenVPN", true
	d.run(100)
	d.want("462 silent")
	d.v.Mute = false
	d.run(1)
	d.want("502 answers")
}

func TestSilenceThenBreak(t *testing.T) {
	d := newDesk(t)
	d.v.Mute = true
	d.run(70)
	d.v.On, d.v.Mute, d.v.Whole = false, false, false
	d.run(5)
	d.v.On = true
	d.run(1)
	d.want("61 silent", "73 up", "76 back")
}

func TestGone(t *testing.T) {
	d := newDesk(t)
	d.now = d.now.Add(30 * time.Second)
	d.Look(d.now, nil, true)
	d.now = d.now.Add(40 * time.Second)
	d.Look(d.now, nil, true)
	d.v.On = false
	d.run(100)
	d.want()
}

func TestFixed(t *testing.T) {
	d := newDesk(t)
	d.v.On, d.v.Fixed = false, true
	d.run(100)
	d.want()
}

// Windows: the service of a connection goes when it is turned off, and also when
// it does not start.
func TestServiceIsGone(t *testing.T) {
	d := newDesk(t)
	d.v.On, d.end = false, vpn.EndGone
	d.run(100)
	d.want()

	d = newDesk(t)
	d.v.On = false
	d.run(4)
	d.end = vpn.EndUnknown // starting
	d.run(2)
	d.end = vpn.EndGone
	d.run(20)
	d.want("3 up", "8 up", "16 lost", "23 up")
	d.v.On = true
	d.run(100)
	d.v.On = false // turned off in WireGuard's own window
	d.run(100)
	d.want("27 back")
}

// A start that fails: for a while the system calls the VPN on.
func TestFailedStart(t *testing.T) {
	d := newDesk(t)
	d.v.Whole = true
	d.run(1)
	d.v.On = false
	d.run(3)
	d.want("4 up")
	d.v.On, d.v.Starting, d.v.Whole, d.end = true, true, false, vpn.EndUnknown
	d.run(3)
	if s := d.States()["x:1"]; s.Lost == nil || s.Stuck {
		t.Errorf("%+v", s)
	}
	d.v.On, d.v.Starting, d.end = false, false, vpn.EndGone
	d.run(30)
	d.want("9 up", "17 lost whole", "24 up")
	d.v.On, d.v.Starting = true, true
	d.run(60)
	d.want()
	d.v.Starting = false
	d.run(20)
	d.want("98 back")
	d.v.On = false // now it is the user
	d.run(200)
	d.want()

	// A start that takes long is no reason to keep silent.
	d = newDesk(t)
	d.v.On = false
	d.run(3)
	d.v.On, d.v.Starting = true, true
	d.run(30)
	d.want("3 up", "16 lost")
}

// A service that starts anew by itself may never be seen off.
func TestStartsAnew(t *testing.T) {
	d := newDesk(t)
	d.v.Starting = true
	d.run(5)
	d.v.Starting = false
	d.run(100)
	d.want()
	d.v.Starting = true
	d.run(30)
	d.v.Starting = false
	d.run(1)
	d.want("121 lost", "136 back")
}
