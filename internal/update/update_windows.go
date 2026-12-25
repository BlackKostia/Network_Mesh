package update

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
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

// InstallAsRoot runs the installer at path if proof says that it is a newer
// version than current. The installer closes this process too.
func InstallAsRoot(path, proof, current string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if !installed(exe) || !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("must run as administrator from the installed copy")
	}
	// Only the administrator can change what is next to the installed program.
	// The installer removes the folder, see installer.nsi.
	dir := filepath.Join(filepath.Dir(exe), "update")
	if err := errors.Join(os.RemoveAll(dir), os.Mkdir(dir, 0o700)); err != nil {
		return err
	}
	file, err := takeOver(dir, "setup.exe", path, proof, current)
	if err != nil {
		os.RemoveAll(dir)
		return err
	}
	return exec.Command(file, "/S", "/RELAUNCH").Run()
}

// Install asks for confirmation and runs the installer, which closes this
// process and opens the new version.
func (r *Release) Install(path, exe string, _ ...string) error {
	_, err := elevate.Run(exe, "install-update", path, proofArg(r.proof))
	return err
}
