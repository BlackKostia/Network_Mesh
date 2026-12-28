//go:build !linux && !windows

package home

import (
	"errors"
	"time"
)

var errUnsupported = errors.New("not available on this system")

func Get() State                { return State{Devices: []Device{}} }
func Look() (*Numbers, error)   { return nil, errUnsupported }
func RunService() error         { return errUnsupported }
func Reapply() error            { return nil }
func install(_, _ string) error { return errUnsupported }
func remove() error             { return nil }
func open(time.Time) error      { return errUnsupported }

func names([]string) error { return errUnsupported }

// Names is only for Linux.
func Names() []Name { return nil }

// Listens is only for Linux.
func Listens() {}
