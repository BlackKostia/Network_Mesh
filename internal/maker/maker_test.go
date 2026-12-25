package maker

import (
	"net"
	"testing"
)

func TestOf(t *testing.T) {
	for mac, want := range map[string]string{
		"b8:27:eb:01:02:03": "Raspberry Pi",
		"00:11:32:aa:bb:cc": "Synology",
		"da:a1:19:00:00:01": "", // made up by a phone
		"90:c6:82:a1:00:00": "Beijing Acorn Networks",
	} {
		m, _ := net.ParseMAC(mac)
		got := Of(m)
		if mac[:2] == "90" { // its first six digits belong to many makers
			if got == "" {
				t.Errorf("%s: nothing", mac)
			}
			continue
		}
		if got != want {
			t.Errorf("%s: %q, want %q", mac, got, want)
		}
	}
	if m, _ := net.ParseMAC("da:a1:19:00:00:01"); !Hidden(m) {
		t.Error("not hidden")
	}
	if n := len(list()); n < 50000 {
		t.Errorf("only %d makers", n)
	}
}
