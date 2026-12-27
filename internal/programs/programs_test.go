//go:build linux

package programs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"network-mesh/internal/command"
)

func TestSplit(t *testing.T) {
	for in, want := range map[string][]string{
		`a  b`: {"a", "b"}, `"/opt/My App/x" --a='b c' d\ e ""`: {"/opt/My App/x", "--a=b c", "d e", ""},
	} {
		if got, err := command.Split(in); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"", "  ", `"a`} {
		if got, err := command.Split(in); err == nil {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestLook(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "firefox")
	os.WriteFile(script, []byte("#!/bin/sh\nif x; then y; fi\nexec /snap/bin/firefox \"$@\"\n"), 0o755)
	path, k, name, err := look([]string{script})
	if err != nil || k != snap || name != "firefox" || path != "/snap/bin/firefox" {
		t.Errorf("Ubuntu's firefox: %q %v %q %v", path, k, name, err)
	}
	if command.FamilyOf("google-chrome-stable") != command.Chromium || command.FamilyOf("/usr/bin/firefox-esr") != command.Firefox || command.FamilyOf("bash", "/usr/bin/zenity") != command.Other {
		t.Error("kinds of browsers")
	}
	args, err := browserArgs(command.Firefox, filepath.Join(dir, "p"), "127.0.0.1:99")
	b, _ := os.ReadFile(filepath.Join(dir, "p", "user.js"))
	if err != nil || len(args) != 3 || !strings.Contains(string(b), `user_pref("network.proxy.socks_port", 99);`) {
		t.Errorf("%q %v %s", args, err, b)
	}
}

func TestEntry(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.desktop")
	os.WriteFile(file, []byte("[Desktop Entry]\nType=Application\nName=Files\nName[uk]=Файли\nIcon=files\nKeywords=folder;\nCategories=GNOME;WebBrowser;\nExec=nautilus --new-window %U\n[Desktop Action x]\nExec=no\n"), 0o644)
	if a, ok := parseEntry(file, "uk"); !ok || a != (App{"Файли", "nautilus --new-window", "Files   folder;", true, "files"}) {
		t.Errorf("%+v %v", a, ok)
	}
}
