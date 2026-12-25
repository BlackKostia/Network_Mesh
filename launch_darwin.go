//go:build !headless

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// scratch puts text into a new file for another program.
func scratch(name, text string, mode os.FileMode) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, "network-mesh", "open")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// The programs have read the earlier ones long ago.
	old, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, f := range old {
		if fi, err := os.Stat(f); err == nil && time.Since(fi.ModTime()) > time.Hour {
			os.Remove(f)
		}
	}
	path := filepath.Join(dir, fmt.Sprintf("%d-%s", time.Now().UnixNano(), name))
	return path, os.WriteFile(path, []byte(text), mode)
}

// inTerminal lets the user's terminal program open a script. That needs no
// permission to control other programs.
func inTerminal(args []string) error {
	line := "exec"
	for _, a := range args {
		line += " '" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	path, err := scratch("connect.command", "#!/bin/sh\nclear\n"+line+"\n", 0o700)
	if err != nil {
		return err
	}
	return exec.Command("/usr/bin/open", path).Run()
}

func start(args []string) error {
	c := exec.Command(args[0], args[1:]...)
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

// notice shows a message without a window.
func notice(text string) {
	exec.Command("/usr/bin/osascript", "-e", "on run argv", "-e", `display notification (item 1 of argv) with title "Network_Mesh"`, "-e", "end run", text).Run()
}

// openDesktop shows the Windows desktop at addr. The program asks for the
// password.
func openDesktop(addr, user, _ string) error {
	text := "full address:s:" + addr + "\r\nprompt for credentials:i:1\r\nauthentication level:i:2\r\n"
	if user != "" {
		text += "username:s:" + user + "\r\n"
	}
	path, err := scratch("desktop.rdp", text, 0o600)
	if err != nil {
		return err
	}
	if exec.Command("/usr/bin/open", path).Run() != nil {
		return errNoDesktop // no program for such files
	}
	return nil
}
