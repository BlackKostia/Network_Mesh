//go:build !headless

package main

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32            = windows.NewLazySystemDLL("user32.dll")
	getWindowRect     = user32.NewProc("GetWindowRect")
	setWindowPos      = user32.NewProc("SetWindowPos")
	getDPIForWindow   = user32.NewProc("GetDpiForWindow")
	systemParameters  = user32.NewProc("SystemParametersInfoW")
	findOwnWindowProc = syscall.NewCallback(findOwnWindow)
)

// besideClock puts the small window beside the clock itself: Wails gives sizes
// in points but moves a window by pixels, so on a screen with a scale of 150%
// the window would be in the middle.
func besideClock() bool {
	var hwnd windows.HWND
	windows.EnumWindows(findOwnWindowProc, unsafe.Pointer(&hwnd))
	if hwnd == 0 {
		return false
	}
	const spiGetWorkArea, swpNoSize, swpNoZOrder, swpNoActivate = 0x30, 1, 4, 0x10
	// Of the main screen, which has the clock, and without the taskbar.
	var area, own windows.Rect
	if ok, _, _ := systemParameters.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&area)), 0); ok == 0 {
		return false
	}
	// A move to a screen with another scale changes the size of the window.
	for range 2 {
		if ok, _, _ := getWindowRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&own))); ok == 0 {
			return false
		}
		gap := int32(miniEdge)
		if getDPIForWindow.Find() == nil { // Windows 10 1607 and newer
			dpi, _, _ := getDPIForWindow.Call(uintptr(hwnd))
			gap = gap * int32(dpi) / 96
		}
		x, y := clockCorner(area, own.Right-own.Left, own.Bottom-own.Top, gap)
		setWindowPos.Call(uintptr(hwnd), 0, uintptr(x), uintptr(y), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
	}
	return true
}

// clockCorner is the place for a window of the given size at the corner with
// the clock. The main screen begins at 0, 0, so an area that begins further
// has the taskbar there.
func clockCorner(area windows.Rect, width, height, gap int32) (x, y int32) {
	x, y = area.Right-width-gap, area.Bottom-height-gap
	if area.Left > 0 {
		x = area.Left + gap
	}
	if area.Top > 0 {
		y = area.Top + gap
	}
	return max(area.Left, x), max(area.Top, y)
}

func findOwnWindow(hwnd windows.HWND, found *windows.HWND) uintptr {
	var pid uint32
	windows.GetWindowThreadProcessId(hwnd, &pid)
	var class [64]uint16
	if pid == windows.GetCurrentProcessId() {
		if n, err := windows.GetClassName(hwnd, &class[0], int32(len(class))); err == nil && windows.UTF16ToString(class[:n]) == "wailsWindow" {
			*found = hwnd
			return 0
		}
	}
	return 1
}
