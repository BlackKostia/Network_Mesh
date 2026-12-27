//go:build !linux && !windows

package lock

import (
	"errors"
	"time"
)

var errUnsupported = errors.New("not supported on this system")

// Get reads the state.
func Get() State { return State{VPNs: []string{}} }

func install(saved) error  { return errUnsupported }
func remove() error        { return nil }
func open(time.Time) error { return errUnsupported }

// RunService is for the other systems.
func RunService() error { return errUnsupported }

// Reapply is for systems where an update has to renew the rules.
func Reapply() error { return nil }
