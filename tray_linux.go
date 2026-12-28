//go:build !headless

package main

import (
	_ "embed"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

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

// showTray sets the look first: the panel can ask before ready runs, and gives
// an icon without a picture the sign of a missing one.
func showTray(look, ready func()) {
	look()
	go keepTray()
	systray.Run(ready, nil)
}

const trayWatcher = "org.kde.StatusNotifierWatcher"

// keepTray puts the icon back on the panel if it is not there. systray tries
// only once at the start and when the panel appears, and misses a panel that
// appears in between, as after logging in.
func keepTray() {
	for {
		time.Sleep(5 * time.Second)
		conn, err := dbus.SessionBus()
		if err != nil || len(conn.Names()) == 0 {
			continue
		}
		watcher := conn.Object(trayWatcher, "/StatusNotifierWatcher")
		v, err := watcher.GetProperty(trayWatcher + ".RegisteredStatusNotifierItems")
		items, ok := v.Value().([]string)
		if err != nil || !ok || trayListed(items, conn.Names()[0], os.Getpid()) {
			continue
		}
		watcher.Call(trayWatcher+".RegisterStatusNotifierItem", 0, "/StatusNotifierItem")
	}
}

// trayListed looks for our icon among those of the panel. Panels write the name
// on the bus and the path in different ways.
func trayListed(items []string, unique string, pid int) bool {
	return slices.ContainsFunc(items, func(item string) bool {
		name, _, _ := strings.Cut(strings.Replace(item, "@", "/", 1), "/")
		return name == unique || name == fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", pid)
	})
}

// trayTap: a click on the icon opens the small window, the other button the menu.
const trayTap = true

// showLook makes the icon show the state of the networks.
func showLook(look string) { systray.SetIcon(pngLook(trayIcon, look, false)) }
