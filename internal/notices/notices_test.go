package notices

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

func TestList(t *testing.T) {
	l, err := all()
	if err != nil {
		t.Fatal(err)
	}
	for _, system := range []string{"linux", "windows", "darwin", "android"} {
		here := l.On(system)
		names := map[string]bool{}
		for _, p := range here.Parts {
			names[p.Name] = true
			if p.License == "" || len(p.Texts) == 0 {
				t.Errorf("%s has no license", p.Name)
			}
			for _, i := range p.Texts {
				if len(here.Texts[i]) < 200 {
					t.Errorf("%s: a short license: %q", p.Name, here.Texts[i])
				}
			}
		}
		for name, want := range map[string]bool{"tailscale.com": true, "Go": true, "ZeroTierOne": system == "android", "golang.zx2c4.com/wireguard/windows": system == "windows"} {
			if names[name] != want {
				t.Errorf("%s on %s: %v", name, system, !want)
			}
		}
	}
	var b strings.Builder
	if err := Print(&b); err != nil || !strings.Contains(b.String(), "Copyright (c) 2020 Tailscale") {
		t.Error(err, b.Len())
	}
}

// The list has to follow go.mod.
func TestCurrent(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("one system checks it for all")
	}
	if out, err := exec.Command("go", "run", "./gen", "-check").CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
