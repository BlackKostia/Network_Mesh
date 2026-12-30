package steer

import (
	"os"
	"testing"

	"github.com/tailscale/wf"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"network-mesh/internal/rescue"
)

func TestRescueKnows(t *testing.T) {
	if rescue.GuardProvider != windows.GUID(guardProvider) {
		t.Error("the provider")
	}
}

// TestRescueFrees needs an administrator, as the machines of GitHub have.
func TestRescueFrees(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") == "" {
		t.Skip("changes the filters of this computer")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ours := func() (n int) {
		s, err := wf.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		rules, err := s.Rules()
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rules {
			if r.Provider == guardProvider {
				n++
			}
		}
		return n
	}
	defer Guard(nil)
	if err := Guard([]Guarded{{Files: []string{exe}}}); err != nil {
		t.Fatal(err)
	}
	if ours() == 0 {
		t.Fatal("no rules")
	}
	// Rules for names that lead to a service which is not there.
	has := func(path string) bool {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
		if err != nil {
			return false
		}
		k.Close()
		return true
	}
	hadPolicy := has(rescue.RulesPolicy)
	var paths []string
	for _, base := range []string{rescue.RulesLocal, rescue.RulesPolicy} {
		path := base + `\` + rescue.SiteNames + "00}"
		k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, path, registry.SET_VALUE)
		if err != nil {
			t.Fatal(err)
		}
		k.Close()
		defer registry.DeleteKey(registry.LOCAL_MACHINE, path)
		paths = append(paths, path)
	}
	if found, err := rescue.Free(); !found || err != nil {
		t.Errorf("found %v, %v", found, err)
	}
	for _, path := range paths {
		if has(path) {
			t.Errorf("%s is left", path)
		}
	}
	if !hadPolicy && has(rescue.RulesPolicy) {
		t.Error("an empty key for policies is left")
	}
	if n := ours(); n > 0 {
		t.Errorf("%d rules are left", n)
	}
	if found, err := rescue.Free(); found || err != nil {
		t.Errorf("a second time: found %v, %v", found, err)
	}
}
