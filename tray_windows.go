//go:build !headless

package main

import _ "embed"

//go:embed tray.ico
var trayIcon []byte

func trayVisible() bool { return true }
