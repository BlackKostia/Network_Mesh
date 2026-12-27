package vpn

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallHelper(t *testing.T) {
	wasRoot, wasSystem := root, system
	defer func() { root, system = wasRoot, wasSystem }()
	t.Setenv("PATH", os.Getenv("PATH"))
	t.Setenv("DEBIAN_FRONTEND", "")
	var ran []string
	var fail error
	system = func(name string, args ...string) (string, error) {
		line := name + " " + strings.Join(args, " ")
		ran = append(ran, line)
		if strings.Contains(line, " install ") {
			return "", fail
		}
		return "", nil
	}
	write := func(path, text string) {
		p := filepath.Join(root, path)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(text), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string { b, _ := os.ReadFile(filepath.Join(root, path)); return string(b) }
	const list, key, pin = "etc/apt/sources.list.d/zerotier.list", "usr/share/keyrings/network-mesh-zerotier.asc", "etc/apt/preferences.d/network-mesh-zerotier"
	mint := func() {
		root, ran, fail = t.TempDir(), nil, nil
		write("usr/bin/apt-get", "")
		write("etc/os-release", "NAME=\"Linux Mint\"\nVERSION_CODENAME=xia\nUBUNTU_CODENAME=noble\n")
	}

	mint()
	if source("zerotier") != fromMaker || source("netbird") != fromMaker || source("openvpn") != fromSystem || source("wireguard") != "" {
		t.Error("wrong sources")
	}
	if err := installHelper("zerotier"); err != nil {
		t.Fatal(err)
	}
	if got := read(list); got != "deb [signed-by=/usr/share/keyrings/network-mesh-zerotier.asc] https://download.zerotier.com/debian/noble noble main\n" {
		t.Errorf("list: %q", got)
	}
	if !strings.Contains(read(key), "BEGIN PGP PUBLIC KEY") || len(ran) != 2 || !strings.HasSuffix(ran[1], "install -y --no-remove zerotier-one") {
		t.Errorf("ran %q", ran)
	}
	if !strings.Contains(read(pin), "Package: *\nPin: origin \"download.zerotier.com\"\nPin-Priority: -1\n") || !strings.Contains(read(pin), "Package: zerotier-one\n") {
		t.Errorf("pin: %q", read(pin))
	}
	// The repository is there now, so nothing is written again.
	write(list, "deb https://download.zerotier.com/debian/noble noble main\n")
	if err := installHelper("zerotier"); err != nil || strings.Contains(read(list), "signed-by") {
		t.Errorf("wrote a second entry: %v", err)
	}

	// A failure leaves apt as it was.
	mint()
	write(list, "# deb https://download.zerotier.com/debian/jammy jammy main\n")
	fail = errors.New("no such package")
	if err := installHelper("zerotier"); err == nil || read(list)[0] != '#' || read(key)+read(pin) != "" {
		t.Errorf("after a failure: %v, %q", err, read(list))
	}

	mint()
	if err := installHelper("openvpn"); err != nil || exists("etc/apt/sources.list.d") {
		t.Errorf("openvpn: %v", err)
	}
	for _, kind := range []string{"", "wireguard", "bash", "../netbird"} {
		if installHelper(kind) == nil {
			t.Errorf("installed %q", kind)
		}
	}
	write("run/ostree-booted", "")
	if source("openvpn") != "" {
		t.Error("a read-only system")
	}
}

func TestNeeds(t *testing.T) {
	there := map[string]bool{"openvpn": true, "netbird": true}
	n := needs(nil, []string{"openvpn", "zerotier", "netbird"}, func(k string) bool { return there[k] })
	if _, ok := n["openvpn"]; ok || len(n) != 2 || n["zerotier"].Stopped || !n["netbird"].Stopped {
		t.Errorf("got %+v", n)
	}
	if n := needs([]VPN{{ID: nbID}}, []string{"netbird"}, func(string) bool { return true }); len(n) != 0 {
		t.Errorf("a running one: %+v", n)
	}
	for text, want := range map[string]string{"Reading…\nE: Unable to locate package x\nE: more": "Unable to locate package x", "one\n two \n": "two", "": ""} {
		if got := lastLine(text); got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
}
