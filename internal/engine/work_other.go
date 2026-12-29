//go:build !linux && !windows

package engine

func atWork(string) bool { return false }
