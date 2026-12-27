//go:build !headless && !linux

package main

// The desktops of Windows 11 and macOS round the corners themselves, and
// Windows 10 has no smooth way.
func roundCorners(bool) {}

func ownCorners() bool { return false }
