//go:build (linux && !android) || darwin

package vault

import "os"

// program is what the administrator's part runs. Tests give a built one.
var program = os.Executable
