//go:build !headless && !linux

package main

import "network-mesh/internal/autostart"

func nameWindows()                    {}
func setWindowIcons(autostart.Target) {}
