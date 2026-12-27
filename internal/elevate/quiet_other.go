//go:build !windows

package elevate

import "errors"

var errOnlyWindows = errors.New("only Windows needs this")

// Setup and RunService are for Windows, which would ask before each action.
func Setup(string, bool) error { return errOnlyWindows }

func RunService() error { return errOnlyWindows }
