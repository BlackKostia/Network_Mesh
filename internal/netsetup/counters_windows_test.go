package netsetup

import (
	"net"
	"testing"
)

func TestCounters(t *testing.T) {
	ifs, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, i := range ifs {
		if i.Flags&net.FlagUp != 0 && i.Flags&net.FlagLoopback == 0 {
			names = append(names, i.Name)
		}
	}
	list := Counters(names)
	seen, busy := map[string]bool{}, false
	for _, c := range list {
		if seen[c.Name] {
			t.Errorf("%s is there twice", c.Name)
		}
		seen[c.Name] = true
		busy = busy || c.In > 0 && c.Out > 0
	}
	if len(seen) != len(names) || !busy {
		t.Errorf("%+v for %q", list, names)
	}
}
