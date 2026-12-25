//go:build !headless

package main

import (
	"cmp"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"network-mesh/internal/api"
	"network-mesh/internal/config"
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
