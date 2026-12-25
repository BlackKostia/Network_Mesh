//go:build !headless && !darwin

package main

import (
	goruntime "runtime"

	"fyne.io/systray"
)

// closeHides means that the close button of the window always hides it, so
// that OnBeforeClose is about quitting only.
const closeHides = false

// startTray shows the icon and stays until the program ends.
func startTray(w *window, ready func()) {
	goruntime.LockOSThread() // Windows delivers messages to the creating thread
	systray.Run(func() {
		systray.SetIcon(trayIcon)
		systray.SetTitle("Network_Mesh")
		systray.SetOnTapped(w.show)
		ready()
	}, nil)
}
