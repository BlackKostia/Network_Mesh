//go:build headless

package main

import (
	"errors"
	"io/fs"

	"network-mesh/internal/programs"
)

func runGUI(string, fs.FS, bool) error {
	return errors.New(`this build has no window; use "network-mesh serve"`)
}

func fromMenu(_, _ string, _ programs.Options, code int, err error) (int, error) { return code, err }
