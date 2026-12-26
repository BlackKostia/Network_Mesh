//go:build !windows

package engine

import (
	"os"
	"syscall"
)

// freeze stops a process where it is, as the sleep of a computer does.
func freeze(pid int, on bool) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	if on {
		return p.Signal(syscall.SIGSTOP)
	}
	return p.Signal(syscall.SIGCONT)
}
