//go:build !windows && !linux

package netsetup

import "io"

// CanOrderNames tells whether OrderNames can work on this system.
const CanOrderNames = false

// OrderNames is not needed here: only Windows has a service that can help.
func OrderNames(io.Writer, NamesOrder) bool { return false }

// OnlyHosts and NamesWhy are for Linux.
func OnlyHosts() bool { return false }

func NamesWhy() string { return "" }

// Guards lists programs that protect the computer and may keep names away.
func Guards() []string { return nil }
