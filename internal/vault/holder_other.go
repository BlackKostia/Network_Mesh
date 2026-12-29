//go:build android || (!linux && !windows && !darwin)

package vault

import (
	"errors"
	"io"
)

const (
	bootName  = "boot"
	quietBoot = false
)

func systemHolders(bool) []Holder { return nil }

// Helper is not used on this system.
func Helper([]string, io.Reader) error { return errors.New("not used on this system") }
