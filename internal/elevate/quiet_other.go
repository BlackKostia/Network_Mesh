//go:build !windows

package elevate

import "errors"

var errOnlyWindows = errors.New("only Windows needs this")

// These are for Windows, which would ask before each action.
func Setup(string, string) error { return errOnlyWindows }

func SetAsks(string, bool) error { return errOnlyWindows }

func Asks() (asks, can bool) { return true, false }

func RunService() error { return errOnlyWindows }
