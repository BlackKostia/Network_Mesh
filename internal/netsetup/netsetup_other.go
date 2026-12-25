//go:build !linux

package netsetup

import (
	"errors"
	"io"
)

var errUnsupported = errors.New("not supported on this system")

func Supported() bool                { return false }
func Applied() Plan                  { return Plan{} }
func NeedsRedirect(uint16) bool      { return false }
func Request(string, Plan) error     { return errUnsupported }
func RequestSudo(string, Plan) error { return errUnsupported }
func Helper(io.Reader) error         { return errUnsupported }
