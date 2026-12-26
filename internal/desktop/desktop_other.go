//go:build !windows

package desktop

// Supported says whether the system can have a Windows desktop at all.
const Supported = false

func Look() (s State, err error)    { return s, nil }
func Set(exe string, on bool) error { return nil }
func Helper(args []string) error    { return errUsage }
