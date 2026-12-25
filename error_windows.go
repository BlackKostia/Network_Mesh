package main

import "golang.org/x/sys/windows"

// showError shows a message box, because a Windows GUI program has no console.
func showError(msg string) {
	text, err := windows.UTF16PtrFromString(msg)
	if err != nil {
		return
	}
	title, _ := windows.UTF16PtrFromString("Tailscale Many")
	windows.MessageBox(0, text, title, windows.MB_ICONERROR|windows.MB_OK)
}
