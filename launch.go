//go:build !headless

package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"network-mesh/internal/api"
	"network-mesh/internal/config"
	"network-mesh/internal/desktop"
	"network-mesh/internal/programs"
)

var errNoDesktop = &config.Error{Code: "no_rdp"}

// These go into the command line of another program.
var (
	userRE = regexp.MustCompile(`^[\p{L}\p{N}_][\p{L}\p{N}_.\\@ $-]{0,63}$`)
	hostRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.:_-]{0,252}$`)
)

// connectTo opens a device in a terminal with SSH, or its desktop. Both go
// through a temporary local port, so they need no proxy settings.
func (w *window) connectTo(in api.Remote) error {
	if in.User != "" && !userRE.MatchString(in.User) {
		return &config.Error{Code: "bad_user"}
	}
	if !hostRE.MatchString(in.Host) {
		return &config.Error{Code: "bad_target", Detail: in.Host}
	}
	if in.Kind == "ssh" {
		if _, err := exec.LookPath("ssh"); err != nil {
			return &config.Error{Code: "no_ssh"}
		}
	}
	port := cmp.Or(in.Port, map[string]uint16{"ssh": 22, "rdp": 3389}[in.Kind])
	var out struct{ Addr string }
	if err := w.call("POST", "session", api.Session{Profile: in.Profile, Host: in.Host, Port: port, User: in.User}, &out); err != nil {
		return err
	}
	if in.Kind == "rdp" {
		ctx, cancel := context.WithTimeout(w.ctx, 8*time.Second)
		defer cancel()
		if !in.Force && !desktop.Answers(ctx, out.Addr) {
			return &config.Error{Code: "no_desktop", Detail: in.Host}
		}
		return openDesktop(out.Addr, in.User, in.Host)
	}
	host, local, err := net.SplitHostPort(out.Addr)
	if err != nil {
		return err
	}
	// The key belongs to the device, not to the changing local port.
	args := []string{"ssh", "-o", "HostKeyAlias=" + strings.ReplaceAll(in.Host, ":", "-"), "-p", local}
	if in.User != "" {
		args = append(args, "-l", in.User)
	}
	return inTerminal(append(args, host))
}

// desktopHost is for the access to the desktop of this computer.
func (w *window) desktopHost() *api.DesktopHost {
	if !desktop.Supported {
		return nil
	}
	return &api.DesktopHost{Look: desktop.Look, Set: func(on bool) error { return declined(desktop.Set(w.target.Exe, on)) }}
}

func (w *window) saveFile(name, text string) (string, error) {
	path, err := runtime.SaveFileDialog(w.ctx, runtime.SaveDialogOptions{DefaultFilename: name})
	if err != nil || path == "" {
		return "", err
	}
	return path, os.WriteFile(path, []byte(text), 0o600)
}

func (w *window) pickFile() (string, error) {
	path, err := runtime.OpenFileDialog(w.ctx, runtime.OpenDialogOptions{})
	if err != nil || path == "" {
		return "", err
	}
	b, err := os.ReadFile(path)
	return string(b), err
}

func (w *window) programsInfo() *api.Programs {
	return &api.Programs{Full: programs.Full, Menu: programs.CanShortcut, Shortcuts: programs.Shortcuts()}
}

var menuText = map[string][2]string{
	"program_runs": {"«%s» уже працює без правила. Закрийте програму й запустіть ще раз.", "“%s” already runs without the rule. Close it and start it again."},
	"snap_program": {"«%s» встановлено як snap, а такі програми не можна обмежити однією мережею.", "“%s” is a snap, and those cannot be kept to one network."},
	"not_found":    {"Правила для цієї програми вже немає. Видаліть ярлик.", "The rule for this program is gone. Delete the shortcut."},
	"no_program":   {"Програму «%s» не знайдено.", "The program “%s” was not found."},
	"no_namespace": {"Система не дозволяє дати програмі власну мережу. Встановіть Network_Mesh із пакета .deb.", "The system does not permit a network of its own for a program. Install Network_Mesh from the .deb package."},
}

// fromMenu starts Network_Mesh itself if the user chose the program before it,
// and shows what went wrong, since the menu has no window for that.
func fromMenu(dir, id string, o programs.Options, code int, err error) (int, error) {
	if errors.Is(err, programs.ErrNoEngine) {
		if exe, xerr := os.Executable(); xerr == nil && start([]string{exe, "-dir", dir, "-hidden"}) == nil {
			for range 40 {
				time.Sleep(500 * time.Millisecond)
				if code, err = programs.Run(dir, id, o, func() {}); !errors.Is(err, programs.ErrNoEngine) {
					break
				}
			}
		}
	}
	if err != nil {
		lang, text := 0, err.Error()
		if cfg, cerr := config.Load(dir); cerr == nil && cfg.Settings.Language == "en" {
			lang = 1
		}
		var ce *config.Error
		if errors.As(err, &ce) && menuText[ce.Code][lang] != "" {
			if text = menuText[ce.Code][lang]; strings.Contains(text, "%s") {
				text = fmt.Sprintf(text, ce.Detail)
			}
		}
		notice(text)
	}
	return code, err
}
