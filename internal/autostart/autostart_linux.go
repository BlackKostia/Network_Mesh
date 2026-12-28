package autostart

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
)

// The names of the unit and of the autostart entry come from the first name of
// the program, Tailscale Many. They stay, so that an update finds them.
const unitName = "tailscale-many.service"

// lingerMark in the unit file says that we turned lingering on, so removing
// the service may turn it off again.
const lingerMark = "# linger enabled by Tailscale Many\n"

func configFile(elem ...string) (string, error) {
	d, err := os.UserConfigDir()
	return filepath.Join(append([]string{d}, elem...)...), err
}

func writeFile(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(text), 0o644)
}

func quoteAll(args []string, r *strings.Replacer) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = `"` + r.Replace(a) + `"`
	}
	return strings.Join(q, " ")
}

func entry(args []string, more string) string {
	// The Exec key is unescaped twice: as a string, then as a command line.
	r := strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", `$`, `\\$`, `%`, `%%`)
	return "[Desktop Entry]\nType=Application\nName=Netmost\nIcon=network-mesh\nTerminal=false\nExec=" +
		quoteAll(args, r) + "\n" + more
}

func desktopEntry(t Target) string {
	// TryExec makes the desktop skip the entry once the program is gone.
	try := strings.ReplaceAll(t.Exe, `\`, `\\`)
	return entry(append([]string{t.Exe}, t.loginArgs()...), "TryExec="+try+"\n")
}

// MenuEntry is the desktop file for the application menu.
func MenuEntry(t Target) string {
	return entry([]string{t.Exe, "-dir", t.Dir}, `Comment=Several Tailscale networks at once, with bridges
Comment[uk]=Кілька мереж Tailscale одночасно та мости між ними
Categories=Network;
StartupWMClass=network-mesh
`)
}

var unitQuote = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`)

func unitFile(t Target) string {
	return `[Unit]
Description=Netmost: several Tailscale networks at once
StartLimitIntervalSec=0
# Quietly do nothing once the program has been uninstalled.
ConditionFileIsExecutable=` + strings.ReplaceAll(t.Exe, "%", "%%") + `

[Service]
ExecStart=` + quoteAll([]string{t.Exe}, unitQuote) + " " + quoteAll(t.serviceArgs(), unitQuote) + `
Restart=on-failure
RestartSec=10

[Install]
WantedBy=default.target
`
}

// has reports whether the file has the text. Files that the program wrote under
// its name before 2027 count as well, or an update would show them as turned off.
func has(path, text string) bool {
	b, err := os.ReadFile(path)
	b = bytes.ReplaceAll(b, []byte("Name=Network_Mesh\n"), []byte("Name=Netmost\n"))
	b = bytes.ReplaceAll(b, []byte("Description=Network_Mesh: "), []byte("Description=Netmost: "))
	return err == nil && bytes.Contains(b, []byte(text))
}

// Login reports whether the program starts at login.
func Login(t Target) bool {
	p, err := configFile("autostart", "tailscale-many.desktop")
	return err == nil && has(p, desktopEntry(t))
}

// SetLogin turns starting at login on or off.
func SetLogin(t Target, on bool) error {
	p, err := configFile("autostart", "tailscale-many.desktop")
	if err != nil {
		return err
	}
	if on {
		return writeFile(p, desktopEntry(t))
	}
	if err := os.Remove(p); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// MoveLogin points an existing entry of another copy of the program to this one.
func MoveLogin(t Target) error {
	p, err := configFile("autostart", "tailscale-many.desktop")
	if err != nil || Login(t) {
		return err
	}
	if _, err := os.Stat(p); err != nil {
		return nil
	}
	return SetLogin(t, true)
}

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, args[0], err, bytes.TrimSpace(out))
	}
	return nil
}

// ServiceSupported reports whether the user's systemd can be reached.
func ServiceSupported() bool {
	return exec.Command("systemctl", "--user", "show-environment").Run() == nil
}

// ServiceInstalled reports whether the service exists for this target.
func ServiceInstalled(t Target) bool {
	p, err := configFile("systemd", "user", unitName)
	return err == nil && has(p, unitFile(t))
}

// ServiceExists reports whether a service has this data directory, even if it
// runs another copy of the program.
func ServiceExists(t Target) bool {
	p, err := configFile("systemd", "user", unitName)
	return err == nil && has(p, quoteAll(t.serviceArgs(), unitQuote)+"\n")
}

// UpdateService is for the Windows installer.
func UpdateService(string) error { return ErrUnsupported }

func lingering(name string) bool {
	_, err := os.Stat("/var/lib/systemd/linger/" + name)
	return err == nil
}

// InstallService creates and starts a systemd user service. Lingering makes
// systemd start it at boot; without that it starts at login.
func InstallService(t Target) error {
	p, err := configFile("systemd", "user", unitName)
	if err != nil {
		return err
	}
	mark := ""
	if has(p, lingerMark) {
		mark = lingerMark
	}
	if u, err := user.Current(); err == nil && !lingering(u.Username) {
		if err := run("loginctl", "enable-linger"); err != nil {
			return err
		}
		mark = lingerMark
	}
	if err := writeFile(p, mark+unitFile(t)); err != nil {
		return err
	}
	if err := run("systemctl", "--user", "daemon-reload"); err != nil {
		return err
	}
	if err := run("systemctl", "--user", "enable", unitName); err != nil {
		return err
	}
	return run("systemctl", "--user", "restart", unitName)
}

// RemoveService stops and deletes the service.
func RemoveService(Target) error {
	p, err := configFile("systemd", "user", unitName)
	if err != nil {
		return err
	}
	if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := run("systemctl", "--user", "disable", "--now", unitName); err != nil {
		return err
	}
	ours := has(p, lingerMark)
	if err := os.Remove(p); err != nil {
		return err
	}
	if ours {
		run("loginctl", "disable-linger") // harmless if it stays on
	}
	return run("systemctl", "--user", "daemon-reload")
}

// RunService runs the service's work until systemd stops it.
func RunService(work func(stop <-chan struct{}) error) error {
	stop := make(chan struct{})
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	go func() { <-ch; close(stop) }()
	return work(stop)
}
