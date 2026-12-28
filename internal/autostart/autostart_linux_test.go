package autostart

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogin(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a := Target{"/opt/my apps/tsm", "/home/u/100%"}
	if Login(a) {
		t.Fatal("on before it was set")
	}
	if err := SetLogin(a, true); err != nil {
		t.Fatal(err)
	}
	if !Login(a) || Login(Target{"/moved/tsm", a.Dir}) {
		t.Fatal("must be on for exactly this executable")
	}
	if err := SetLogin(a, false); err != nil || Login(a) {
		t.Fatal("still on", err)
	}
	if err := SetLogin(a, false); err != nil {
		t.Fatal("turning it off twice:", err)
	}
}

// What was turned on before the program got its present name stays on.
func TestEarlierName(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	a := Target{"/usr/bin/network-mesh", "/home/u/data"}
	old := strings.NewReplacer("Netmost", "Network_Mesh")
	for file, text := range map[string]string{"autostart/tailscale-many.desktop": desktopEntry(a), "systemd/user/" + unitName: unitFile(a)} {
		if err := writeFile(filepath.Join(dir, file), old.Replace(text)); err != nil {
			t.Fatal(err)
		}
	}
	if !Login(a) || !ServiceInstalled(a) {
		t.Fatal("an update has turned it off")
	}
}

func TestUnitFile(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "my apps", "tsm")
	os.MkdirAll(filepath.Dir(exe), 0o755)
	os.WriteFile(exe, nil, 0o755)
	unit := filepath.Join(t.TempDir(), unitName)
	os.WriteFile(unit, []byte(lingerMark+unitFile(Target{exe, "/home/u/100% $HOME"})), 0o644)
	if _, err := exec.LookPath("systemd-analyze"); err != nil {
		t.Skip("no systemd-analyze")
	}
	out, _ := exec.Command("systemd-analyze", "--user", "verify", unit).CombinedOutput()
	if strings.Contains(string(out), unitName) {
		t.Errorf("%s", out)
	}
}
