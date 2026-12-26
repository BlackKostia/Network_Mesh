//go:build !headless && !linux

package main

// Only Linux needs its own way, see mini_linux.go.
func openMini() bool            { return false }
func closeMini(windowSize) bool { return false }
