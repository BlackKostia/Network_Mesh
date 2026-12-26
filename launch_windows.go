//go:build !headless

package main

import (
	"net"
	"os/exec"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"network-mesh/internal/config"
)

// inTerminal runs ssh in a window of its own, which stays open if ssh could not
// connect. The caller has checked that no argument means anything to cmd.
func inTerminal(args []string) error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	exe, err := windows.UTF16PtrFromString(filepath.Join(dir, "cmd.exe"))
	if err != nil {
		return err
	}
	line, err := windows.UTF16PtrFromString(`cmd.exe /d /s /c "` + windows.ComposeCommandLine(args) + ` & if errorlevel 255 pause"`)
	if err != nil {
		return err
	}
	// Package exec would connect the input and output of ssh to nothing instead of
	// the new window.
	var info windows.StartupInfo
	info.Cb = uint32(unsafe.Sizeof(info))
	var p windows.ProcessInformation
	if err := windows.CreateProcess(exe, line, nil, nil, false, windows.CREATE_NEW_CONSOLE, nil, nil, &info, &p); err != nil {
		return err
	}
	windows.CloseHandle(p.Thread)
	return windows.CloseHandle(p.Process)
}

// openDesktop shows the Windows desktop at addr. The program asks for the
// password.
func openDesktop(addr, user, _ string) error {
	// Since Windows 11 23H2 the user can uninstall it.
	exe := findProgram("mstsc.exe")
	if exe == "" {
		return &config.Error{Code: "no_mstsc"}
	}
	if host, _, err := net.SplitHostPort(addr); err == nil && user != "" {
		// The program takes a name only from here or from a file, and it warns of
		// files that are not signed.
		k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Microsoft\Terminal Server Client\Servers\`+host, registry.SET_VALUE)
		if err == nil {
			k.SetStringValue("UsernameHint", user)
			k.Close()
		}
	}
	c := exec.Command(exe, "/v:"+addr)
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

func start(args []string) error {
	c := exec.Command(args[0], args[1:]...)
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

func notice(text string) { showError(text) }
