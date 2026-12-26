//go:build !windows

package main

func showError(string) {}

// console is only needed on Windows.
func console() {}
