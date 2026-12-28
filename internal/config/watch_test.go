package config

import (
	"fmt"
	"testing"
)

func TestWatch(t *testing.T) {
	for in, want := range map[string]string{
		"https://Photos.example/album?x=1": "photos.example 443",
		"http://10.0.0.5:8080/":            "10.0.0.5 8080",
		"10.0.0.5":                         "10.0.0.5 0",
		"printer":                          "printer 0",
		"10.0.0.5:445":                     "10.0.0.5 445",
		"site.example/page":                "site.example 0",
		"[fd00::1]:80":                     "fd00::1 80",
		"fd00::1":                          "fd00::1 0",
		"https://[fd00::1]/":               "fd00::1 443",
		"rdp://desk":                       "desk 3389",
		"пошта.укр":                        "xn--80a1acn3a.xn--j1amh 0",
		"127.0.0.1":                        "bad_target",
		"https://me:secret@a.example":      "bad_target",
		"a b":                              "bad_target",
		"":                                 "bad_target",
		"a:99999":                          "bad_port",
		"a:0":                              "bad_port",
		"-oProxyCommand=x":                 "bad_target",
	} {
		w := Watch{Host: in}
		got := ""
		if err := w.normalize(); err != nil {
			got = err.(*Error).Code
		} else {
			got = fmt.Sprint(w.Host, " ", w.Port)
			if again := w; again.normalize() != nil || again != w {
				t.Errorf("%q changes when it is saved again: %v", in, again)
			}
		}
		if got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
	c := Default()
	c.Watches = []Watch{{ID: "1", Net: "if:wg0", Host: "10.0.0.1"}, {ID: "2", Net: "if:wg1", Host: "10.0.0.1"}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.DropNetwork("if:wg1")
	if len(c.Watches) != 1 {
		t.Error(c.Watches)
	}
	c.Watches = append(c.Watches, c.Watches[0])
	if err := c.Validate(); err == nil || err.(*Error).Code != "watch_taken" {
		t.Error(err)
	}
	c.Watches = []Watch{{ID: "1", Net: "if:wg0", Host: "10.0.0.1"}, {ID: "2", Net: "if:wg0", Host: "10.0.0.2"}}
	from := Default()
	from.Watches = []Watch{{ID: "3", Name: "new", Net: "if:wg0", Host: "10.0.0.1"}, {ID: "2", Net: "if:wg0", Host: "10.0.0.3"}}
	c.Merge(from, false)
	if err := c.Validate(); err != nil || len(c.Watches) != 2 {
		t.Error(err, c.Watches)
	}
	for i := range maxWatches {
		c.Watches = append(c.Watches, Watch{ID: fmt.Sprint("m", i), Net: "if:wg0", Host: fmt.Sprint("10.1.0.", i+1)})
	}
	if err := c.Validate(); err == nil || err.(*Error).Code != "watch_many" {
		t.Error(err)
	}
}
