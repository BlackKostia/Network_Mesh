//go:build !linux

package home

import "context"

// LookWiFi is only for Linux so far.
func LookWiFi() (*WiFi, error) { return nil, nil }

func PrepareWiFi(context.Context, string, string) (string, error) { return "", errUnsupported }

func RemoveWiFi() error { return nil }
