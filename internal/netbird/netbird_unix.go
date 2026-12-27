//go:build !windows

package netbird

import (
	"net"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

func places() []string {
	if runtime.GOOS == "darwin" { // users own the folders of Homebrew
		return []string{"/Applications/NetBird.app/Contents/MacOS/netbird"}
	}
	return []string{"/usr/bin/netbird", "/usr/local/bin/netbird"}
}

func hide(*exec.Cmd) {}

// listens reports whether the service is there, because the command would wait
// for it.
func listens() bool {
	more, _ := filepath.Glob("/var/run/netbird/*.sock")
	for _, p := range append([]string{"/var/run/netbird.sock"}, more...) {
		if c, err := net.DialTimeout("unix", p, time.Second); err == nil {
			c.Close()
			return true
		}
	}
	return false
}
