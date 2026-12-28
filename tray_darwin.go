//go:build !headless

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
void macSetup(void);
*/
import "C"

import (
	_ "embed"
	"sync/atomic"

	"fyne.io/systray"
)

// closeHides: on a Mac, closing the window leaves the program running, and
// Quit ends it. Wails asks OnBeforeClose for both, and a refusal there would
// also stop the user from logging out.
const closeHides = true

//go:embed icons/menubar.png
var trayIcon []byte // black with transparency; macOS chooses the color

func trayVisible() bool { return true }

// trayTap: on a Mac a click on the menu bar opens a menu, as everywhere there.
const trayTap = false

var (
	macWindow atomic.Pointer[window]
	macTray   func()
)

// startTray shows the icon in the menu bar. It runs in the window's event loop,
// because macOS has only one. A click opens the menu, as everywhere on a Mac.
func startTray(w *window, ready func()) {
	macWindow.Store(w)
	macTray, _ = systray.RunWithExternalLoop(func() {
		systray.SetTemplateIcon(trayIcon, trayIcon)
		ready()
	}, nil)
	C.macSetup()
}

//export macReady
func macReady() { macTray() }

// macReopen is a click on the icon in the Dock while the window is hidden.
//
//export macReopen
func macReopen() {
	if w := macWindow.Load(); w != nil {
		go w.show()
	}
}

// showLook makes the icon show the state of the networks.
func showLook(look string) {
	b := pngLook(trayIcon, look, true)
	systray.SetTemplateIcon(b, b)
}

func showTip(tip string) { systray.SetTooltip(tip) }
