package main

import (
	"log"
	"os"

	"golang.org/x/sys/windows"
)

// attached means that somebody reads what the program prints.
var attached bool

// console connects the program to the terminal that it was started in. Windows
// does so by itself only for programs without a window.
func console() {
	const parent = ^uint32(0)
	missing := func(std uint32) bool {
		h, err := windows.GetStdHandle(std)
		return err != nil || h == 0 || h == windows.InvalidHandle
	}
	noOut, noErr := missing(windows.STD_OUTPUT_HANDLE), missing(windows.STD_ERROR_HANDLE)
	if !noOut && !noErr {
		return
	}
	attach := windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole")
	if ok, _, _ := attach.Call(uintptr(parent)); ok == 0 {
		return
	}
	f, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		return
	}
	attached = true
	if noOut {
		os.Stdout = f
	}
	if noErr {
		os.Stderr = f
		log.SetOutput(f)
	}
}

// showError shows a message box if the program has no terminal.
func showError(msg string) {
	if attached {
		return // it is printed already
	}
	text, err := windows.UTF16PtrFromString(msg)
	if err != nil {
		return
	}
	title, _ := windows.UTF16PtrFromString("Network_Mesh")
	windows.MessageBox(0, text, title, windows.MB_ICONERROR|windows.MB_OK)
}
