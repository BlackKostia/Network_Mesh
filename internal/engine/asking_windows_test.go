package engine

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"network-mesh/internal/netsetup"
)

func TestDecideNames(t *testing.T) {
	var a askedNames
	rules := func(file string) (string, bool) {
		id := map[string]string{"game": "1", "work": "2"}[file]
		return id, id != ""
	}
	for i, x := range []struct {
		name  string
		who   []string
		id    string
		usual bool
	}{
		{"a.com", []string{"chrome"}, "", true},
		{"a.com", nil, "", true},
		{"a.com", []string{"game"}, "1", false},
		{"a.com", nil, "1", false}, // Windows asks again by itself
		{"b.com", nil, "", true},
		{"a.com", []string{"game", "work"}, "2", false},
		{"a.com", []string{"chrome", "game"}, "1", true},
		{"a.com", nil, "", true}, // chrome wanted it too
		{"c.com", []string{"", "game"}, "1", false},
		{"c.com", []string{""}, "1", false},
		{"d.com", []string{""}, "", false}, // by a program that is gone
	} {
		if id, usual := a.decide(x.name, x.who, rules); id != x.id || usual != x.usual {
			t.Errorf("%d: %q %v", i, id, usual)
		}
	}
}

func TestAskAll(t *testing.T) {
	msg := func(code dnsmessage.RCode, answers byte) []byte {
		return []byte{1, 2, 0x81, 0x80 | byte(code), 0, 1, 0, answers, 0, 0, 0, 0}
	}
	fail, none, nx, yes := msg(dnsmessage.RCodeServerFailure, 0), msg(0, 0), msg(dnsmessage.RCodeNameError, 0), msg(0, 1)
	yes2 := append(msg(0, 1), 2)
	type reply struct {
		out  []byte
		wait time.Duration
	}
	for name, x := range map[string]struct {
		replies []reply // one server for each adapter
		want    []byte
		most    time.Duration
	}{
		"nobody":             {nil, nil, 50 * time.Millisecond},
		"the first":          {[]reply{{yes, 0}, {yes2, 0}}, yes, 50 * time.Millisecond},
		"only the second":    {[]reply{{nx, 0}, {yes2, 0}}, yes2, 50 * time.Millisecond},
		"the first is slow":  {[]reply{{yes, 2 * time.Second}, {yes2, 0}}, yes2, 500 * time.Millisecond},
		"no such name":       {[]reply{{nx, 0}, {fail, 0}}, nx, 50 * time.Millisecond},
		"the better nothing": {[]reply{{fail, 0}, {none, 0}}, none, 50 * time.Millisecond},
		"there, but no IPv6": {[]reply{{nx, 0}, {none, 0}}, none, 50 * time.Millisecond},
		"silence":            {[]reply{{nil, 0}, {nil, 0}}, nil, 50 * time.Millisecond},
	} {
		var l []netsetup.Server
		for i := range x.replies {
			l = append(l, netsetup.Server{Index: uint32(i), Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.1")}})
		}
		start := time.Now()
		got := askAll(context.Background(), l, nil, false, func(ctx context.Context, i uint32, _ netip.Addr, _ []byte, _ bool) []byte {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(x.replies[i].wait):
				return x.replies[i].out
			}
		})
		if string(got) != string(x.want) || time.Since(start) > x.most {
			t.Errorf("%s: %v after %v", name, got, time.Since(start))
		}
	}
}
