//go:build !headless

package main

import (
	_ "embed"

	"fyne.io/systray"
)

//go:embed icons/tray.ico
var trayIcon []byte

func trayVisible() bool { return true }

// trayTap: a click on the icon opens the small window, the other button the menu.
const trayTap = true

// showLook makes the icon show the state of the networks.
func showLook(look string) { systray.SetIcon(icoLook(trayIcon, look)) }
