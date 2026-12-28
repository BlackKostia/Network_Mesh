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
	editor = "no-such-program"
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
	write("sys/class/net/other/uevent", "DEVTYPE=wireguard\n")
	write("sys/class/net/tun0/tun_flags", "0x1001\n") // the one of NetworkManager
	write("sys/class/net/tun1/tun_flags", "0x1001\n")
	write("sys/class/net/vnet0/tun_flags", "0x1002\n")
	write("sys/class/net/ztabc/tun_flags", "0x1002\n")
	write("sys/class/net/tsmany0/tun_flags", "0x1001\n")
	write("proc/77/comm", "openvpn\n")
	var ran []string
	address, secondaries := "", ""
	system = func(name string, args ...string) (string, error) {
		line := name + " " + strings.Join(args, " ")
		ran = append(ran, line)
		switch {
		case strings.HasPrefix(line, "nmcli -t"):
			return `u1:vpn:yes:eth0:/run/NetworkManager/system-connections/netplan-NM-a.nmconnection:yes:activating:Work\: main
u2:wireguard:no::/etc/NetworkManager/system-connections/b.nmconnection:yes::wg-nm
u3:wireguard:yes:hand:/run/NetworkManager/system-connections/hand.nmconnection:no:activated:hand
u4:802-3-ethernet:yes:eth0:/etc/x:yes:activated:Wired
u5:wireguard:yes:other:/run/NetworkManager/system-connections/other.nmconnection:no:activated:other
`, nil
		case strings.HasPrefix(line, "nmcli -g IP4.ADDRESS"):
			return address + "\n", nil
		case line == "nmcli -g connection.secondaries connection show u4":
			return secondaries + "\n", nil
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
		{ID: "ovpn:home", Kind: "OpenVPN", Name: "home", Auto: "no"}, {ID: "if:tun1", Kind: "OpenVPN", Name: "tun1", On: true, Fixed: true, Devs: []string{"tun1"}}, {ID: "nm:u1", Kind: "OpenVPN", Name: "Work: main", On: true, Starting: true, Edit: true, CanOnly: true, Auto: "no"},
		{ID: "wg:hand", Kind: "WireGuard", Name: "hand", On: true, Auto: "no", Devs: []string{"hand"}}, {ID: "wg:office", Kind: "WireGuard", Name: "office", On: true, Auto: "no", Devs: []string{"office"}}, {ID: "if:other", Kind: "WireGuard", Name: "other", On: true, Fixed: true, Devs: []string{"other"}},
		{ID: "nm:u2", Kind: "WireGuard", Name: "wg-nm", Edit: true, CanOnly: true, Auto: "yes"}, {ID: "zt:", Kind: "ZeroTier", Name: "ZeroTier", Edit: true, Auto: "yes"},
	}
	if got := Find([]string{"wg:office", "wg:../x", "nm:evil"}); !reflect.DeepEqual(got.VPNs, want) {
		t.Errorf("got %+v", got.VPNs)
	}
	secondaries = "u0,u1" // the wired connection brings its VPN along
	for _, v := range Find(nil).VPNs {
		if v.ID == "nm:u1" && v.Auto != "yes" {
			t.Errorf("got %+v", v)
		}
	}
	secondaries = ""
	// Two tunnels and one unknown connection: a guess could be wrong. With one
	// tunnel, or with an address, it is clear.
	os.RemoveAll(filepath.Join(root, "sys/class/net/tun1"))
	for dev, a := range map[string]string{"tun0": "", "lo": "127.0.0.1/8"} {
		address = a
		for _, v := range Find(nil).VPNs {
			if v.ID == "nm:u1" && !reflect.DeepEqual(v.Devs, []string{dev}) {
				t.Errorf("address %q: adapters %q", address, v.Devs)
			}
		}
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
