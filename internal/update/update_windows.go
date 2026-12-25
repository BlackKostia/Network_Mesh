package update

import (
	"errors"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"

	"network-mesh/internal/elevate"
)

func installerName(version string) string { return "network-mesh-setup-" + version + ".exe" }

// installed reports whether this copy came from the installer.
func installed(exe string) bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `Software\Microsoft\Windows\CurrentVersion\Uninstall\TailscaleMany`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return false
	}
	defer k.Close()
	dir, _, err := k.GetStringValue("InstallLocation")
	return err == nil && strings.EqualFold(filepath.Clean(dir), filepath.Dir(exe))
}

// InstallAsRoot is not used on Windows.
func InstallAsRoot(string, string) error { return errors.New("not used on this system") }

// Install asks for confirmation and runs the installer, which closes this
// process and opens the new version.
func (r *Release) Install(path, _ string, _ ...string) error {
	_, err := elevate.Run(path, "/S", "/RELAUNCH")
	return err
}
