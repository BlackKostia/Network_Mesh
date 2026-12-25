//go:build !headless

package main

import (
	"strings"

	"network-mesh/internal/autostart"
	"network-mesh/internal/update"
)

var appIcon []byte // macOS takes the icon from the app

// integrate lets an installed program take over from a downloaded copy.
func integrate(t autostart.Target) error {
	if strings.HasPrefix(t.Exe, update.App+"/") {
		return autostart.MoveLogin(t)
	}
	return nil
}
