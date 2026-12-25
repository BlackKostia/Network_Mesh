//go:build !linux && !windows && !darwin

package netsetup

import (
	"errors"
	"io"
	"net/netip"
)

var errUnsupported = errors.New("not supported on this system")

func Supported() bool                { return false }
func Applied() Plan                  { return Plan{} }
func NeedsRedirect(uint16) bool      { return false }
func Request(string, Plan) error     { return errUnsupported }
func RequestSudo(string, Plan) error { return errUnsupported }
func Defaults() []string             { return nil }
func Routes() []SysRoute             { return nil }
func Upstreams() []netip.Addr        { return nil }
func DNSOf(string) []netip.Addr      { return nil }
func validIface(string) bool         { return false }
func Helper(io.Reader) error         { return errUnsupported }
func Reapply() error                 { return errUnsupported }

// HelperArg is for systems that cannot pass the plan as input.
func HelperArg(string) error { return errors.New("not used on this system") }

// RunService is only for Windows.
func RunService() error { return errors.New("not used on this system") }
