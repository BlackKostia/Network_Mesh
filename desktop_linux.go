//go:build !headless

package main

import (
	"bytes"
	_ "embed"
	"os"
	"path/filepath"
	"strings"

	"network-mesh/internal/autostart"
)

//go:embed icons/app.png
var appIcon []byte

func dataHome() (string, error) {
	if data := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(data) {
		return data, nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".local", "share"), err
}

// integrate puts a downloaded copy of the program and its icon in the user's
// application menu. Wayland desktops also take the icon of the window and of
// the taskbar from there. A copy from the package has a system-wide entry, and
// takes over from a downloaded one.
func integrate(t autostart.Target) error {
	installed := strings.HasPrefix(t.Exe, "/usr/")
	data, err := dataHome()
	if err != nil {
		return err
	}
	// The entry from when the program was called Tailscale Many.
	os.Remove(filepath.Join(data, "icons", "hicolor", "256x256", "apps", "tailscale-many.png"))
	os.Remove(filepath.Join(data, "applications", "tailscale-many.desktop"))
	for path, want := range map[string][]byte{
		filepath.Join(data, "icons", iconFile):                      appIcon,
		filepath.Join(data, "applications", "network-mesh.desktop"): []byte(autostart.MenuEntry(t)),
	} {
		if installed {
			os.Remove(path) // it would hide the system-wide entry
			continue
		}
		if have, err := os.ReadFile(path); err == nil && bytes.Equal(have, want) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, want, 0o644); err != nil {
			return err
		}
	}
	if installed {
		return autostart.MoveLogin(t)
	}
	return nil
}
