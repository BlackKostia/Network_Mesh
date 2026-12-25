package vpn

import (
	"slices"
	"testing"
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
