// Package autostart starts the program at login and runs it as a background
// service that works before anybody logs in.
package autostart

import "errors"

// ErrUnsupported means that this system has no supported service manager.
var ErrUnsupported = errors.New("not supported on this system")

// ErrDeclined means that the user did not confirm the administrator prompt.
var ErrDeclined = errors.New("administrator rights were not granted")

// Target is what to start: this executable with one data directory.
type Target struct{ Exe, Dir string }

func (t Target) loginArgs() []string   { return []string{"-dir", t.Dir, "-hidden"} }
func (t Target) serviceArgs() []string { return []string{"-dir", t.Dir, "service", "run"} }
