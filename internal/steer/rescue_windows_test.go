package steer

import (
	"os"
	"testing"

	"github.com/tailscale/wf"
	"golang.org/x/sys/windows"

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
	if found, err := rescue.Free(); !found || err != nil {
		t.Errorf("found %v, %v", found, err)
	}
	if n := ours(); n > 0 {
		t.Errorf("%d rules are left", n)
	}
	if found, err := rescue.Free(); found || err != nil {
		t.Errorf("a second time: found %v, %v", found, err)
	}
}
