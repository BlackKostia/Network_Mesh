package update

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"network-mesh/internal/elevate"
	"network-mesh/internal/launchd"
)

// App is where the package puts the program.
const App = "/Applications/Network_Mesh.app"

func installerName(version string) string { return "network-mesh-" + version + "-macos.pkg" }

// installed reports whether this copy came from the package.
func installed(exe string) bool {
	_, err := os.Stat("/var/db/receipts/" + launchd.BundleID + ".plist")
	return err == nil && strings.HasPrefix(exe, App+"/")
}

func quote(args []string) string {
	out := ""
	for _, a := range args {
		out += " '" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return out
}

// relaunch installs the package, waits for the old window to close and opens
// the new version with args.
func relaunch(install []string, log string, old int, app string, args []string) string {
	return quote(install) + " >" + quote([]string{log}) + " 2>&1 </dev/null || exit\n" +
		"n=0\nwhile kill -0 " + strconv.Itoa(old) + " 2>/dev/null && [ $n -lt 100 ]; do sleep 0.2; n=$((n+1)); done\n" +
		"exec /usr/bin/open" + quote(append([]string{app, "--args"}, args...))
}

// InstallAsRoot installs the package at path if proof says that it is a newer
// version than current.
func InstallAsRoot(path, proof, current string) error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}
	dir, err := os.MkdirTemp("/private/var/tmp", "network-mesh-") // only root can open it
	if err != nil {
		return err
	}
	file, err := takeOver(dir, "network-mesh.pkg", path, proof, current)
	if err != nil {
		os.RemoveAll(dir)
		return err
	}
	// The package closes every process of this program, so a shell takes the
	// place of this one.
	script := `/usr/sbin/installer -pkg "$1" -target /; s=$?; rm -rf "$2"; exit $s`
	err = syscall.Exec("/bin/sh", []string{"sh", "-c", script, "sh", file, dir}, os.Environ())
	os.RemoveAll(dir)
	return err
}

// Install asks for the password and installs the package. The package closes
// this process; a shell of its own then opens the new version with args.
func (r *Release) Install(path, exe string, args ...string) error {
	log := path + ".log"
	cmd := elevate.Command(exe, "install-update", path, proofArg(r.proof))
	c := exec.Command("/bin/sh", "-c", relaunch(cmd, log, os.Getpid(), App, args))
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err := c.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		b, _ := os.ReadFile(log)
		if elevate.Declined(string(b)) {
			return elevate.ErrDeclined
		}
		return errors.New(strings.TrimSpace(string(b)))
	}
	return err
}
