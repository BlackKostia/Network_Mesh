// Package elevate runs this program once more with administrator rights, after
// the system's own password prompt or confirmation.
package elevate

import "errors"

// ErrDeclined means that the user did not confirm the prompt.
var ErrDeclined = errors.New("administrator rights were not granted")
