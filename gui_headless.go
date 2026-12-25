//go:build headless

package main

import (
	"errors"
	"io/fs"
)

func runGUI(string, fs.FS, bool) error {
	return errors.New(`this build has no window; use "tailscale-many serve"`)
}
