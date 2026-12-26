package netsetup

import (
	"maps"
	"strings"
	"testing"
)

func TestWithHosts(t *testing.T) {
	for _, old := range []string{"", "# Copyright\r\n127.0.0.1 localhost", "10.0.0.1\tnas.home.tsm # mine\n\n", "\xef\xbb\xbf::1 localhost\r\n", "# \xcf\xf0\xe8\xe2\xb3\xf2\r\n"} {
		one, err := withHosts([]byte(old), map[string]string{"nas.home.tsm": "198.18.0.1", "pc.home.tsm": "198.18.0.2"})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(one), old) || !strings.Contains(string(one), "\n198.18.0.2 pc.home.tsm\r\n") {
			t.Errorf("%q became %q", old, one)
		}
		if mine := strings.Contains(old, "nas.home"); mine == strings.Contains(string(one), "198.18.0.1 nas.home.tsm") {
			t.Errorf("the user's own name: %q", one)
		}
		two, _ := withHosts(append(one, "10.9.9.9 later\r\n"...), map[string]string{"pc.home.tsm": "198.18.0.3"})
		if strings.Contains(string(two), "198.18.0.2") || strings.Count(string(two), "Network_Mesh begin") != 1 {
			t.Errorf("replaced: %q", two)
		}
		if none, _ := withHosts(two, nil); string(none) != old+"10.9.9.9 later\r\n" {
			t.Errorf("%q was left as %q", old, none)
		}
	}
	if _, err := withHosts([]byte("\xff\xfe1\x00"), nil); err == nil {
		t.Error("UTF-16 was changed")
	}
	if cut, _ := withHosts([]byte("a\r\n"+hostsBegin+"198.18.0.1 x.tsm\r\n"), nil); !strings.HasPrefix(string(cut), "a\r\n") || strings.Contains(string(cut), "begin") {
		t.Errorf("%q", cut)
	}
}

func TestAllowedHosts(t *testing.T) {
	p := Plan{Addr: "10.213.77.1/24", Routes: []string{"198.18.0.0/16"}, Domains: []string{"tsm", "git.example.com", "mesh.example.com"}}
	got := allowedHosts(p, map[string]string{
		"nas.home.tsm": "198.18.0.1", "git.example.com": "198.18.0.2", "check.tsm": "10.213.77.254", // fine
		"bank.example": "198.18.0.1", "evilgit.example.com": "198.18.0.1", "tsm": "198.18.0.1", "x.tsm": "8.8.8.8", "y.tsm": "::1", "a b.tsm": "198.18.0.1", "z.tsm\n1.1.1.1 q": "198.18.0.1",
	})
	if want := map[string]string{"nas.home.tsm": "198.18.0.1", "git.example.com": "198.18.0.2", "check.tsm": "10.213.77.254"}; !maps.Equal(got, want) {
		t.Errorf("%v", got)
	}
}
