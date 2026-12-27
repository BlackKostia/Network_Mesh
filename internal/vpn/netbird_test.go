package vpn

import (
	"context"
	"errors"
	"testing"

	"network-mesh/internal/netbird"
)

func TestNetBird(t *testing.T) {
	was := askNetBird
	defer func() { askNetBird = was }()
	var s *netbird.Status
	askNetBird = func(context.Context) (*netbird.Status, error) {
		if s == nil {
			return nil, netbird.ErrNone
		}
		return s, nil
	}
	if l := netBird(); len(l) != 0 {
		t.Errorf("there without the program: %+v", l)
	}
	s = &netbird.Status{State: "Connected", IP: "127.0.0.1/8", Name: "pc.netbird.cloud"}
	if v := netBird()[0]; !v.On || v.Login || !v.System || v.Name != "NetBird" || len(v.Devs) != 1 || v.Devs[0] == "wt0" {
		t.Errorf("on: %+v", v)
	}
	s = &netbird.Status{State: "NeedsLogin"}
	if v := netBird()[0]; v.On || !v.Login || len(v.Devs) != 1 {
		t.Errorf("without a sign-in: %+v", v)
	}
}

func TestCheckNetBird(t *testing.T) {
	for _, tt := range []struct{ server, key, want string }{
		{"", "", ""}, {"nb.example.com", "", "https://nb.example.com"}, {"http://10.0.0.1:8081/", "9F0C2A31-0000-4000-8000-000000000001", "http://10.0.0.1:8081"},
		{"file:///etc", "", "error"}, {"https://", "", "error"}, {"", "a b", "error"},
	} {
		got, err := checkNetBird(tt.server, tt.key)
		if err != nil {
			got = "error"
		}
		if got != tt.want {
			t.Errorf("%q: got %q, %v", tt.server, got, err)
		}
	}
	if err := noNetBird(errors.New("x")); err.Error() != "x" {
		t.Error(err)
	}
}
