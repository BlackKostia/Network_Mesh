//go:build !headless

package main

import (
	"net"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// inTerminal runs ssh in a window of its own, which stays open if ssh could not
// connect. The caller has checked that no argument means anything to cmd.
func inTerminal(args []string) error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	c := exec.Command(filepath.Join(dir, "cmd.exe"))
	c.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_CONSOLE,
		CmdLine:       `cmd.exe /d /s /c "` + windows.ComposeCommandLine(args) + ` & if errorlevel 255 pause"`,
	}
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

// openDesktop shows the Windows desktop at addr. The program asks for the
// password.
func openDesktop(addr, user, _ string) error {
	if host, _, err := net.SplitHostPort(addr); err == nil && user != "" {
		// The program takes a name only from here or from a file, and it warns of
		// files that are not signed.
		k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Microsoft\Terminal Server Client\Servers\`+host, registry.SET_VALUE)
		if err == nil {
			k.SetStringValue("UsernameHint", user)
			k.Close()
		}
	}
	c := exec.Command("mstsc.exe", "/v:"+addr)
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
