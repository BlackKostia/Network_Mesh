//go:build !headless

package main

import _ "embed"

//go:embed icons/tray.ico
var trayIcon []byte

func trayVisible() bool { return true }
