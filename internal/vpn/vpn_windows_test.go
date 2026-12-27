package vpn

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestOpenVPNParts(t *testing.T) {
	got := openvpnParts("client\r\nca ca.crt\r\ncert \"my cert.crt\"\r\nkey ..\\up.key\r\nkey C:\\x\\y.key\r\ntls-auth ta.key 1\r\nauth-user-pass\r\ncrl-verify [inline]\r\n<ca>\r\nca2\r\n</ca>\r\nremote a.example 1194\r\n")
	if want := []string{"ca.crt", "my cert.crt", "ta.key"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestCheckWireGuard(t *testing.T) {
	const good = "[Interface]\nPrivateKey = yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk=\nAddress = 10.0.0.1/24\n"
	if err := checkWireGuard("office", good); err != nil {
		t.Error(err)
	}
	for name, text := range map[string]string{"a b": good, "nul": good, "x": "[Interface]\nPrivateKey = no\n", "../x": good} {
		if checkWireGuard(name, text) == nil {
			t.Errorf("%q %q passed", name, text)
		}
	}
}

func TestTunnelFile(t *testing.T) {
	for command, want := range map[string]string{
		`"C:\Program Files\WireGuard\wireguard.exe" /tunnelservice "C:\Program Files\WireGuard\Data\Configurations\home.conf.dpapi"`: `C:\Program Files\WireGuard\Data\Configurations\home.conf.dpapi`,
		`"C:\Program Files\WireGuard\wireguard.exe" /tunnelservice D:\vpn\Office.CONF`:                                               `D:\vpn\Office.CONF`,
		`C:\other\vpn.exe -service office`: "",
		"":                                 "",
	} {
		if got := tunnelFile(command); got != want {
			t.Errorf("%s: %q, want %q", command, got, want)
		}
	}
	if !inWireGuardDir(strings.ToUpper(wireguardDir())+`\x.conf`) || inWireGuardDir(`D:\vpn\x.conf`) || inWireGuardDir("") {
		t.Error("the folder of the official program")
	}
}

func TestLocalPath(t *testing.T) {
	for path, want := range map[string]bool{`D:\vpn\home.conf`: true, `\\server\vpn\home.conf`: false, `\\?\UNC\server\x.conf`: false, `home.conf`: false, `D:home.conf`: false, `D:\a.conf:b.conf`: false, ``: false} {
		if localRE.MatchString(path) != want {
			t.Errorf("%s: %v", path, !want)
		}
	}
}

func TestOnlyAdmins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.conf")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := onlyAdmins(path); err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	if got := sd.String(); strings.Count(got, "(") != 2 || !strings.Contains(got, ";;;SY)") || !strings.Contains(got, ";;;BA)") {
		t.Error(got)
	}
}
