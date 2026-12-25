//go:build !headless

package main

import (
	"os"
	"strings"

	"tailscale-many/internal/autostart"
)

var appIcon []byte // Windows takes the icon from the executable

// integrate lets an installed program take over from a downloaded copy.
func integrate(t autostart.Target) error {
	if p := os.Getenv("ProgramFiles"); p != "" && strings.HasPrefix(strings.ToLower(t.Exe), strings.ToLower(p)) {
		return autostart.MoveLogin(t)
	}
	return nil
}
