//go:build !linux

package watch

import "time"

// Starts knows nothing here.
func Starts() time.Time { return time.Time{} }
