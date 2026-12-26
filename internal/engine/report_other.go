//go:build !linux && !windows && !darwin

package engine

func systemName() string { return "" }
