//go:build !headless

package main

import (
	"errors"
	"os/exec"

	"github.com/godbus/dbus/v5"
)

// terminals and what they need before a command.
var terminals = [][]string{
	{"x-terminal-emulator", "-e"}, {"gnome-terminal", "--"}, {"konsole", "-e"}, {"mate-terminal", "-x"},
	{"xfce4-terminal", "-x"}, {"kitty"}, {"alacritty", "-e"}, {"xterm", "-e"},
}

func start(args []string) error {
	c := exec.Command(args[0], args[1:]...)
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

func inTerminal(args []string) error {
	for _, t := range terminals {
		if _, err := exec.LookPath(t[0]); err == nil {
			return start(append(append([]string{}, t...), args...))
		}
	}
	return errors.New("no terminal program found")
}

// openDesktop shows the Windows desktop at addr.
func openDesktop(addr, user, name string) error {
	for _, exe := range []string{"xfreerdp3", "xfreerdp"} {
		if _, err := exec.LookPath(exe); err == nil {
			// The terminal asks for the password. The certificate is named after
			// the device, not after the local port.
			args := []string{exe, "/v:" + addr, "/cert:tofu", "/dynamic-resolution", "/t:" + name}
			if user != "" {
				args = append(args, "/u:"+user)
			}
			return inTerminal(args)
		}
	}
	if _, err := exec.LookPath("remmina"); err == nil {
		if user != "" {
			addr = user + "@" + addr
		}
		return start([]string{"remmina", "-c", "rdp://" + addr})
	}
	return errNoDesktop
}

// notice shows a message without a window.
func notice(text string) {
	c, err := dbus.SessionBus()
	if err != nil {
		return
	}
	c.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications").Call("org.freedesktop.Notifications.Notify", 0,
		"Network_Mesh", uint32(0), "network-mesh", "Network_Mesh", text, []string{}, map[string]dbus.Variant{}, int32(-1))
}
