package autostart

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"network-mesh/internal/elevate"
	"network-mesh/internal/launchd"
)

const (
	loginLabel   = launchd.BundleID + ".login"
	serviceLabel = launchd.BundleID + ".service"
)

func loginFile() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", loginLabel+".plist"), err
}

func loginJob(t Target) launchd.Job {
	return launchd.Job{Label: loginLabel, Args: append([]string{t.Exe}, t.loginArgs()...), Agent: true}
}

func has(path, text string) bool {
	b, err := os.ReadFile(path)
	return err == nil && string(b) == text
}

// Login reports whether the program starts at login.
func Login(t Target) bool {
	p, err := loginFile()
	return err == nil && has(p, loginJob(t).Plist())
}

// SetLogin turns starting at login on or off. launchd reads the file at the
// next login. Telling it now would start a second copy, or stop this one.
func SetLogin(t Target, on bool) error {
	p, err := loginFile()
	if err != nil {
		return err
	}
	if !on {
		if err := os.Remove(p); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(loginJob(t).Plist()), 0o644)
}

// MoveLogin points an existing entry of another copy of the program to this one.
func MoveLogin(t Target) error {
	p, err := loginFile()
	if err != nil || Login(t) {
		return err
	}
	if _, err := os.Stat(p); err != nil {
		return nil
	}
	return SetLogin(t, true)
}

// ServiceSupported reports whether this system can run the service.
func ServiceSupported() bool { return true }

// serviceJob runs the engine as the owner of the data directory. Starting
// before login takes a daemon of the system, but it has only the user's rights.
func serviceJob(t Target) (launchd.Job, error) {
	fi, err := os.Stat(t.Dir)
	if err != nil {
		return launchd.Job{}, err
	}
	uid := fi.Sys().(*syscall.Stat_t).Uid
	if uid == 0 {
		return launchd.Job{}, fmt.Errorf("%s belongs to root; start the program once as an ordinary user", t.Dir)
	}
	u, err := user.LookupId(strconv.Itoa(int(uid)))
	if err != nil {
		return launchd.Job{}, err
	}
	return launchd.Job{Label: serviceLabel, Args: append([]string{t.Exe}, t.serviceArgs()...), User: u.Username, Home: u.HomeDir, Keep: "failure"}, nil
}

// ServiceInstalled reports whether the service exists for this target.
func ServiceInstalled(t Target) bool {
	j, err := serviceJob(t)
	return err == nil && has(launchd.DaemonFile(serviceLabel), j.Plist())
}

// ServiceExists reports whether a service has this data directory, even if it
// runs another copy of the program.
func ServiceExists(t Target) bool {
	b, err := os.ReadFile(launchd.DaemonFile(serviceLabel))
	if err != nil {
		return false
	}
	// All arguments but the program itself.
	_, want, _ := strings.Cut(launchd.Job{Args: append([]string{"|"}, t.serviceArgs()...)}.Plist(), "<string>|</string>")
	want, _, _ = strings.Cut(want, "</array>")
	return strings.Contains(string(b), want)
}

// UpdateService starts an existing service again. The installer calls this
// after it has replaced the program, which always has the same place.
func UpdateService(string) error {
	if _, err := os.Stat(launchd.DaemonFile(serviceLabel)); err != nil {
		return nil
	}
	return errors.Join(launchd.Stop(serviceLabel), launchd.Start(serviceLabel))
}

// InstallService creates and starts the service, asking for administrator
// rights if needed.
func InstallService(t Target) error {
	if os.Geteuid() != 0 {
		return runElevated(t, "install")
	}
	j, err := serviceJob(t)
	if err != nil {
		return err
	}
	if err := j.Install(); err != nil {
		return errors.Join(err, launchd.Remove(serviceLabel))
	}
	return nil
}

// RemoveService stops and deletes the service, asking for administrator rights
// if needed.
func RemoveService(t Target) error {
	if _, err := os.Stat(launchd.DaemonFile(serviceLabel)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if os.Geteuid() != 0 {
		return runElevated(t, "remove")
	}
	return launchd.Remove(serviceLabel)
}

func runElevated(t Target, action string) error {
	_, err := elevate.Run(t.Exe, "-dir", t.Dir, "service", action)
	return err
}

// RunService runs the service's work until launchd stops it.
func RunService(work func(stop <-chan struct{}) error) error {
	stop := make(chan struct{})
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	go func() { <-ch; close(stop) }()
	return work(stop)
}
