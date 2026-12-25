//go:build !headless

package main

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func inTerminal(args []string) error {
	c := exec.Command(args[0], args[1:]...)
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE}
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

// openDesktop shows the Windows desktop at addr. The program asks for the user.
func openDesktop(addr, _, _ string) error {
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
