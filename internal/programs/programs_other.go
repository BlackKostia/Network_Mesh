//go:build !linux && !windows && !darwin

package programs

import "errors"

var errUnsupported = errors.New("not supported on this system")

const (
	Full        = false
	CanShortcut = false
)

func Run(string, string, Options, func()) (int, error) { return 0, errUnsupported }
func Start(string, string, string, bool) error         { return errUnsupported }
func Inside(string, string, []string) error            { return errUnsupported }
func Reporter() (func(), func(error))                  { return func() {}, func(error) {} }
func Installed(string) []App                           { return []App{} }
func iconReader() func(string) (string, []byte) {
	return func(string) (string, []byte) { return "", nil }
}
func Shortcut(string, string, string, string, bool) error { return errUnsupported }
func Shortcuts() []string                                 { return []string{} }
