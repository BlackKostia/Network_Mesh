//go:build !headless && !linux && !windows

package main

import "context"

// Linux and Windows need their own way, see mini_linux.go and mini_windows.go.
func openMini(context.Context) bool              { return false }
func closeMini(context.Context, windowSize) bool { return false }
