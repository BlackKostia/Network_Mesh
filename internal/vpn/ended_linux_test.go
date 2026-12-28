package vpn

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

// The signals are those of NetworkManager 1.46 with a real OpenVPN server.
func TestEnds(t *testing.T) {
	type sig struct {
		member        string
		state, reason uint32
	}
	for name, c := range map[string]struct {
		signals []sig
		want    End
	}{
		"turned off":       {[]sig{{"VpnStateChanged", 7, 2}, {"StateChanged", 4, 2}}, EndUser},
		"cable pulled":     {[]sig{{"StateChanged", 4, 3}, {"VpnStateChanged", 7, 3}}, EndFault},
		"client died":      {[]sig{{"VpnStateChanged", 6, 0}, {"VpnStateChanged", 7, 4}, {"StateChanged", 4, 0}}, EndFault},
		"server came back": {[]sig{{"VpnStateChanged", 6, 0}, {"StateChanged", 4, 0}}, EndFault},
		"wrong password":   {[]sig{{"VpnStateChanged", 6, 10}, {"StateChanged", 4, 0}}, EndLogin},
		"nothing is said":  {[]sig{{"StateChanged", 4, 0}}, EndUnknown},
	} {
		e := nmEnds{uuids: map[dbus.ObjectPath]string{"/1": "a"}, why: map[string]End{"a": EndUser}}
		e.note("/1", "StateChanged", nmOn, 1)
		for _, s := range c.signals {
			e.note("/1", s.member, s.state, s.reason)
			e.note("/2", s.member, s.state, 2) // some other connection
		}
		if e.why["a"] != c.want || len(e.why) > 1 {
			t.Errorf("%s: %v, want %v", name, e.why, c.want)
		}
	}
}

func TestNeverSaved(t *testing.T) {
	for in, want := range map[string]bool{"0": false, "1": false, " 2": true, "3": true, "4": false, "6": true, "": false, "x": false} {
		if neverSaved(in) != want {
			t.Errorf("%q: want %v", in, want)
		}
	}
}
