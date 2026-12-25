package update

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"network-mesh/internal/elevate"
)

func installerName(version string) string {
	return "network-mesh_" + version + "_" + runtime.GOARCH + ".deb"
}

// installed reports whether this copy came from the package.
func installed(exe string) bool {
	_, err := os.Stat("/var/lib/dpkg/info/network-mesh.list")
	return err == nil && exe == "/usr/bin/network-mesh"
}

// Install asks for the password and installs the package. The package closes
// this process; a shell of its own then opens the new version with args.
func Install(path, exe string, args ...string) error {
	log := path + ".log"
	// The old window needs a moment to close. A new one would only call it up.
	script := `file=$1 log=$2 old=$3; shift 3
pkexec apt-get install -y "$file" >"$log" 2>&1 </dev/null || exit
n=0
while kill -0 "$old" 2>/dev/null && [ $n -lt 100 ]; do sleep 0.2; n=$((n+1)); done
exec "$@" >>"$log" 2>&1`
	c := exec.Command("sh", append([]string{"-c", script, "sh", path, log, strconv.Itoa(os.Getpid()), exe}, args...)...)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err := c.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		b, _ := os.ReadFile(log)
		text := strings.TrimSpace(string(b))
		if ee.ExitCode() == 126 || ee.ExitCode() == 127 && !strings.Contains(text, "not found") {
			return elevate.ErrDeclined
		}
		if i := strings.LastIndex(text, "\nE: "); i >= 0 {
			text = text[i+1:]
		}
		return errors.New(text)
	}
	return err
}
