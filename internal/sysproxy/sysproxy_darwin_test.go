package sysproxy

import (
	"os"
	"testing"
)

// TestMac changes the proxy settings of the machine, so it runs only on
// request.
func TestMac(t *testing.T) {
	if os.Getenv("NM_MAC_TEST") == "" {
		t.Skip("set NM_MAC_TEST")
	}
	const a, b = "http://127.0.0.1:11055/proxy.pac?v=1", "http://127.0.0.1:11055/proxy.pac?v=2"
	list, err := services()
	t.Logf("%+v", list)
	if err != nil || len(list) == 0 {
		t.Fatal(err)
	}
	if addr, on := Enabled(); on {
		t.Fatalf("already on: %s", addr)
	}
	defer Disable()
	for _, want := range []string{a, b} {
		if err := Enable(want); err != nil {
			t.Fatal(err)
		}
		if addr, on := Enabled(); !on || addr != want {
			t.Errorf("got %q", addr)
		}
	}
	if err := Disable(); err != nil {
		t.Error(err)
	}
	if addr, on := Enabled(); on {
		t.Errorf("still on: %s", addr)
	}
	// Somebody else's proxy stays.
	name := list[0].Name
	if _, err := run("/usr/sbin/networksetup", "-setautoproxyurl", name, "http://proxy.example/x.pac"); err != nil {
		t.Fatal(err)
	}
	defer run("/usr/sbin/networksetup", "-setautoproxystate", name, "off")
	err = Enable(a)
	t.Logf("with a foreign proxy on %s: %v", name, err)
	list, _ = services()
	if list[0].addr() != "http://proxy.example/x.pac" {
		t.Errorf("replaced: %+v", list[0])
	}
}
