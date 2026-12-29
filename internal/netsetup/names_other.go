//go:build !windows && !linux

package netsetup

import (
	"errors"
	"io"
)

// CanOrderNames tells whether OrderNames can work on this system.
const CanOrderNames = false

// OrderNames is not needed here: only Windows has a service that can help.
func OrderNames(io.Writer, NamesOrder) bool { return false }

// OnlyHosts and NamesWhy are for Linux.
func OnlyHosts() bool { return false }

func NamesWhy() string { return "" }

// Guards lists programs that protect the computer and may keep names away.
func Guards() []string { return nil }

// NamesService is only for Linux.
func NamesService(bool) error { return errors.New("not used on this system") }
