//go:build !headless

package main

import (
	"context"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

var (
	user32              = windows.NewLazySystemDLL("user32.dll")
	setWindowPos        = user32.NewProc("SetWindowPos")
	showWindow          = user32.NewProc("ShowWindow")
	isIconic            = user32.NewProc("IsIconic")
	isZoomed            = user32.NewProc("IsZoomed")
	setForegroundWindow = user32.NewProc("SetForegroundWindow")
	getWindowLong       = user32.NewProc("GetWindowLongPtrW")
	setWindowLong       = user32.NewProc("SetWindowLongPtrW")
	getDPIForWindow     = user32.NewProc("GetDpiForWindow")
	systemParameters    = user32.NewProc("SystemParametersInfoW")
	findOwnWindowProc   = syscall.NewCallback(findOwnWindow)
)

const (
	gwlStyle, gwlExStyle = -16, -20
	// The title bar with its buttons and the edge for resizing.
	wsTitle                       = 0xC00000 | 0x40000 | 0x80000 | 0x20000 | 0x10000
	wsState                       = 0x10000000 | 0x1000000 | 0x20000000 // visible, maximised, minimised
	wsExAppWindow, wsExToolWindow = 0x40000, 0x80
	swpNoSize, swpNoMove          = 1, 2
	swpNoZOrder                   = 4
	swpNoActivate                 = 0x10
	swpFrameChanged               = 0x20
	hwndTopmost                   = ^uintptr(0)
	dwmTransitionsOff             = 3
	dwmCloak                      = 13
	dwmCorners, dwmRound          = 33, 2
	spiGetWorkArea                = 0x30
	miniPaint                     = 80 * time.Millisecond
)

// usualStyle is what the window looked like before it became the small one.
var usualStyle struct {
	sync.Mutex
	style, exStyle uintptr
}

// openMini shows the small window at the corner with the clock, without a
// title bar and a button on the taskbar. Wails would show it at the old place
// first, and gives sizes in points but moves a window by pixels, so on a
// screen with a scale of 150% it would be in the middle.
func openMini(ctx context.Context) bool {
	hwnd := ownWindow()
	if hwnd == 0 {
		return false
	}
	// Of the main screen, which has the clock, and without the taskbar.
	var area windows.Rect
	if ok, _, _ := systemParameters.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&area)), 0); ok == 0 {
		return false
	}
	// Nobody sees a cloaked window, though for the system it is shown.
	dwm(hwnd, dwmTransitionsOff, 1)
	dwm(hwnd, dwmCloak, 1)
	defer dwm(hwnd, dwmCloak, 0)
	for range 2 { // a minimised window can have been maximised before
		icon, _, _ := isIconic.Call(uintptr(hwnd))
		zoom, _, _ := isZoomed.Call(uintptr(hwnd))
		if icon != 0 || zoom != 0 {
			showWindow.Call(uintptr(hwnd), windows.SW_SHOWNORMAL)
		}
	}
	showWindow.Call(uintptr(hwnd), windows.SW_HIDE)
	runtime.WindowSetMinSize(ctx, miniWidth, miniHeight-200)

	usualStyle.Lock()
	style, exStyle := windowLong(hwnd, gwlStyle), windowLong(hwnd, gwlExStyle)
	usualStyle.style, usualStyle.exStyle = style, exStyle
	usualStyle.Unlock()
	setWindowLongTo(hwnd, gwlStyle, style&^wsTitle)
	setWindowLongTo(hwnd, gwlExStyle, exStyle&^wsExAppWindow|wsExToolWindow)
	dwm(hwnd, dwmCorners, dwmRound) // only Windows 11 knows it

	// A move to a screen with another scale changes the size of the window.
	for range 2 {
		dpi := int32(96)
		if getDPIForWindow.Find() == nil { // Windows 10 1607 and newer
			if n, _, _ := getDPIForWindow.Call(uintptr(hwnd)); n != 0 {
				dpi = int32(n)
			}
		}
		gap := miniEdge * dpi / 96
		width, height := miniWidth*dpi/96, min(miniHeight*dpi/96, area.Bottom-area.Top-2*gap)
		x, y := clockCorner(area, width, height, gap)
		setWindowPos.Call(uintptr(hwnd), hwndTopmost, uintptr(x), uintptr(y), uintptr(width), uintptr(height), swpNoActivate|swpFrameChanged)
	}
	showWindow.Call(uintptr(hwnd), windows.SW_SHOW)
	setForegroundWindow.Call(uintptr(hwnd))
	time.Sleep(miniPaint) // the page draws itself in the new size
	return true
}

// closeMini hides the window and gives it back its title bar. Wails does the
// rest.
func closeMini(context.Context, windowSize) bool {
	hwnd := ownWindow()
	usualStyle.Lock()
	style, exStyle := usualStyle.style, usualStyle.exStyle
	usualStyle.style = 0
	usualStyle.Unlock()
	if hwnd == 0 || style == 0 {
		return false
	}
	showWindow.Call(uintptr(hwnd), windows.SW_HIDE) // the taskbar looks at the style only when a window appears
	setWindowLongTo(hwnd, gwlStyle, style&^wsState)
	setWindowLongTo(hwnd, gwlExStyle, exStyle)
	setWindowPos.Call(uintptr(hwnd), 0, 0, 0, 0, 0, swpNoSize|swpNoMove|swpNoZOrder|swpNoActivate|swpFrameChanged)
	dwm(hwnd, dwmTransitionsOff, 0)
	return false
}

func windowLong(hwnd windows.HWND, index int) uintptr {
	v, _, _ := getWindowLong.Call(uintptr(hwnd), uintptr(index))
	return v
}

func setWindowLongTo(hwnd windows.HWND, index int, v uintptr) {
	setWindowLong.Call(uintptr(hwnd), uintptr(index), v)
}

// dwm changes how the desktop draws the window. Old systems lack some of it.
func dwm(hwnd windows.HWND, attribute uint32, v int32) {
	windows.DwmSetWindowAttribute(hwnd, attribute, unsafe.Pointer(&v), uint32(unsafe.Sizeof(v)))
}

func ownWindow() (hwnd windows.HWND) {
	windows.EnumWindows(findOwnWindowProc, unsafe.Pointer(&hwnd))
	return hwnd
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
