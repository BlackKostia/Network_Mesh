package update

import (
	"errors"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"network-mesh/internal/config"
	"network-mesh/internal/elevate"
)

// fetchRE recognizes that apt could not get what the package needs.
var fetchRE = regexp.MustCompile(`(?m)^E: (Unable to fetch some archives|Failed to fetch|Some index files failed)`)

func installerName(version string) string {
	return "network-mesh_" + version + "_" + runtime.GOARCH + ".deb"
}

// installed reports whether this copy came from the package.
func installed(exe string) bool {
	_, err := os.Stat("/var/lib/dpkg/info/network-mesh.list")
	return err == nil && exe == "/usr/bin/network-mesh"
}

// aptScript installs the package $1 and deletes the folder $2. A package that
// it needs may be gone from the archive under the version that the computer
// remembers, so the second try asks for the lists again. The third one does
// without the packages that are only recommended.
const aptScript = `export DEBIAN_FRONTEND=noninteractive
add() { apt-get install -y -o DPkg::Lock::Timeout=120 "$@"; }
add "$1" || { apt-get update -o DPkg::Lock::Timeout=120; add "$1"; } || add --no-install-recommends "$1"
s=$?; rm -rf "$2"; exit $s`

// InstallAsRoot installs the package at path if proof says that it is a newer
// version than current.
func InstallAsRoot(path, proof, current string) error {
	if os.Geteuid() != 0 {
		return errors.New("must run as root")
	}
	os.Setenv("PATH", "/usr/sbin:/usr/bin:/sbin:/bin")
	dir, err := os.MkdirTemp("/var/tmp", "network-mesh-") // only root can open it
	if err != nil {
		return err
	}
	file, err := takeOver(dir, "network-mesh.deb", path, proof, current)
	if err != nil {
		os.RemoveAll(dir)
		return err
	}
	// The package closes every process of this program, so a shell takes the
	// place of this one.
	err = syscall.Exec("/bin/sh", []string{"sh", "-c", aptScript, "sh", file, dir}, os.Environ())
	os.RemoveAll(dir)
	return err
}

// Install asks for the password and installs the package. The package closes
// this process; a shell of its own then opens the new version with args.
func (r *Release) Install(path, exe string, args ...string) error {
	log := path + ".log"
	// The old window needs a moment to close. A new one would only call it up.
	script := `file=$1 sum=$2 log=$3 old=$4; shift 4
pkexec "$1" install-update "$file" "$sum" >"$log" 2>&1 </dev/null || exit
n=0
while kill -0 "$old" 2>/dev/null && [ $n -lt 100 ]; do sleep 0.2; n=$((n+1)); done
exec "$@" >>"$log" 2>&1`
	c := exec.Command("sh", append([]string{"-c", script, "sh", path, proofArg(r.proof), log, strconv.Itoa(os.Getpid()), exe}, args...)...)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err := c.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		b, _ := os.ReadFile(log)
		text := strings.TrimSpace(string(b))
		if ee.ExitCode() == 126 || ee.ExitCode() == 127 && !strings.Contains(text, "not found") {
			return elevate.ErrDeclined
		}
		if fetchRE.MatchString(text) {
			return &config.Error{Code: "update_packages"}
		}
		if i := strings.LastIndex(text, "\nE: "); i >= 0 {
			text = text[i+1:]
		}
		return errors.New(text)
	}
	return err
}
