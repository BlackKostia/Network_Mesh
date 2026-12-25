package vpn

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestFindAndHelper(t *testing.T) {
	root = t.TempDir()
	write := func(path, text string) {
		p := filepath.Join(root, path)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(text), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	write("etc/wireguard/office.conf", "")
	write("etc/wireguard/hand.conf", "")
	write("etc/wireguard/bad name.conf", "")
	write("etc/openvpn/client/home.conf", "")
	write("sys/class/net/hand/uevent", "DEVTYPE=wireguard\nINTERFACE=hand\n")
	var ran []string
	system = func(name string, args ...string) (string, error) {
		line := name + " " + strings.Join(args, " ")
		ran = append(ran, line)
		switch {
		case strings.HasPrefix(line, "nmcli -t"):
			return `u1:vpn:yes:/etc/NetworkManager/system-connections/a.nmconnection:Work\: main
u2:wireguard:no:/etc/NetworkManager/system-connections/b.nmconnection:wg-nm
u3:wireguard:yes:/run/NetworkManager/system-connections/hand.nmconnection:hand
u4:802-3-ethernet:yes:/etc/x:Wired
`, nil
		case strings.HasPrefix(line, "nmcli -g"):
			return "org.freedesktop.NetworkManager.openvpn\n", nil
		case strings.HasPrefix(line, "systemctl list-units"):
			return "wg-quick@office.service loaded active exited WireGuard\nzerotier-one.service loaded inactive dead ZeroTier\n", nil
		case strings.HasPrefix(line, "systemctl list-unit-files"):
			return "zerotier-one.service enabled enabled\nwg-quick@.service disabled enabled\n", nil
		}
		return "", nil
	}
	want := []VPN{
		{"ovpn:home", "OpenVPN", "home", false}, {"nm:u1", "OpenVPN", "Work: main", true},
		{"wg:hand", "WireGuard", "hand", true}, {"wg:office", "WireGuard", "office", true},
		{"nm:u2", "WireGuard", "wg-nm", false}, {"zt:", "ZeroTier", "ZeroTier", false},
	}
	if got := Find([]string{"wg:office", "wg:../x", "nm:evil"}); !reflect.DeepEqual(got.VPNs, want) {
		t.Errorf("got %+v", got.VPNs)
	}

	for _, tt := range []struct{ args, want string }{
		{"up wg:office", "systemctl start wg-quick@office.service"},
		{"down wg:hand", "systemctl stop wg-quick@hand.service;wg-quick down hand"},
		{"down ovpn:home", "systemctl stop openvpn-client@home.service"},
		{"up zt:", "systemctl start zerotier-one.service"},
		{"up wg:../../tmp/x", ""}, {"up nm:u1", ""}, {"up wg:-x", ""}, {"enable wg:office", ""},
	} {
		ran = nil
		err := Helper(strings.Fields(tt.args), nil)
		if got := strings.Join(ran, ";"); got != tt.want || (err != nil) != (tt.want == "") {
			t.Errorf("%s: ran %q, %v", tt.args, got, err)
		}
	}
	var out bytes.Buffer
	Helper([]string{"scan"}, &out)
	if f := strings.Fields(out.String()); len(f) != 3 {
		t.Errorf("scan: %q", f)
	}
}
