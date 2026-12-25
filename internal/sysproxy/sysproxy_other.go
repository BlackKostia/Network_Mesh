//go:build !windows && !darwin

package sysproxy

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const schema = "org.gnome.system.proxy" // Cinnamon, MATE and Firefox use it too

// kde returns the tools for the settings of KDE Plasma, or empty names.
func kde() (read, write string) {
	if !strings.Contains(strings.ToUpper(os.Getenv("XDG_CURRENT_DESKTOP")), "KDE") {
		return "", ""
	}
	for _, v := range []string{"6", "5"} {
		if _, err := exec.LookPath("kwriteconfig" + v); err == nil {
			return "kreadconfig" + v, "kwriteconfig" + v
		}
	}
	return "", ""
}

func run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil {
		return "", fmt.Errorf("%s: %w: %s", name, err, s)
	}
	return s, nil
}

func gnome() bool {
	_, err := run("gsettings", "get", schema, "mode")
	return err == nil
}

// Supported reports whether this package can change the system's settings.
func Supported() bool {
	_, write := kde()
	return write != "" || gnome()
}

func current() (addr string, other bool) {
	if read, _ := kde(); read != "" {
		get := func(key string) string {
			s, _ := run(read, "--file", "kioslaverc", "--group", "Proxy Settings", "--key", key)
			return s
		}
		switch get("ProxyType") {
		case "", "0":
			return "", false
		case "2":
			return get("Proxy Config Script"), false
		}
		return "", true
	}
	get := func(key string) string {
		s, _ := run("gsettings", "get", schema, key)
		return strings.Trim(s, "'")
	}
	switch get("mode") {
	case "", "none":
		return "", false
	case "auto":
		addr = get("autoconfig-url")
		return addr, addr == "" // automatic discovery
	}
	return "", true
}

func set(addr string) error {
	var errs []error
	if _, write := kde(); write != "" {
		put := func(key, value string) {
			_, err := run(write, "--file", "kioslaverc", "--group", "Proxy Settings", "--key", key, value)
			errs = append(errs, err)
		}
		if addr == "" {
			put("ProxyType", "0")
		} else {
			put("Proxy Config Script", addr)
			put("ProxyType", "2")
		}
		// Running KDE programs reload their settings on this signal.
		run("dbus-send", "--type=signal", "/KIO/Scheduler", "org.kde.KIO.Scheduler.reparseSlaveConfiguration", "string:")
		if !gnome() { // Firefox reads the GNOME settings here too
			return errors.Join(errs...)
		}
	}
	put := func(key, value string) {
		_, err := run("gsettings", "set", schema, key, value)
		errs = append(errs, err)
	}
	if addr == "" {
		put("mode", "none")
		put("autoconfig-url", "")
	} else {
		put("autoconfig-url", addr)
		put("mode", "auto")
	}
	return errors.Join(errs...)
}
