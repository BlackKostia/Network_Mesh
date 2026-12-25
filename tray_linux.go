//go:build !headless

package main

import (
	_ "embed"

	"fyne.io/systray"
	"github.com/godbus/dbus/v5"
)

//go:embed icons/tray.png
var trayIcon []byte

// trayVisible reports whether the desktop shows tray icons. GNOME needs the
// AppIndicator extension for that.
func trayVisible() bool {
	conn, err := dbus.SessionBus()
	if err != nil {
		return false
	}
	var has bool
	err = conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, "org.kde.StatusNotifierWatcher").Store(&has)
	return err == nil && has
}

// trayTap: a click on the icon opens the small window, the other button the menu.
const trayTap = true

// showLook makes the icon show the state of the networks.
func showLook(look string) { systray.SetIcon(pngLook(trayIcon, look, false)) }
