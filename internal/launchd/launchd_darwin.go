// Package launchd registers programs with the service manager of macOS.
package launchd

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"time"
)

// BundleID names the program in macOS, and starts the names of its jobs.
const BundleID = "com.blackkostia.networkmesh"

// Job is something that launchd starts.
type Job struct {
	Label string
	Args  []string
	User  string // empty means root for a daemon, and the user for an agent
	Home  string // launchd itself does not always say where it is
	Keep  string // when to start it again: "always", "failure" or empty
	Agent bool   // belongs to a login, with a window
}

func text(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s))
	return "<string>" + b.String() + "</string>"
}

// Plist describes the job in launchd's format.
func (j Job) Plist() string {
	var b bytes.Buffer
	b.WriteString(xml.Header + `<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
`)
	add := func(key, value string) { fmt.Fprintf(&b, "\t<key>%s</key>\n\t%s\n", key, value) }
	add("Label", text(j.Label))
	args := "<array>\n"
	for _, a := range j.Args {
		args += "\t\t" + text(a) + "\n"
	}
	add("ProgramArguments", args+"\t</array>")
	add("RunAtLoad", "<true/>")
	if j.User != "" {
		add("UserName", text(j.User))
	}
	if j.Home != "" {
		add("EnvironmentVariables", "<dict><key>HOME</key>"+text(j.Home)+"</dict>")
	}
	switch j.Keep {
	case "always":
		add("KeepAlive", "<true/>")
	case "failure":
		add("KeepAlive", "<dict><key>SuccessfulExit</key><false/></dict>")
	}
	if j.Agent {
		add("LimitLoadToSessionType", text("Aqua"))
		add("ProcessType", text("Interactive")) // not slowed down in the background
	}
	// System Settings lists the job under the program's name.
	add("AssociatedBundleIdentifiers", text(BundleID))
	b.WriteString("</dict>\n</plist>\n")
	return b.String()
}

// DaemonFile is where the description of a daemon is.
func DaemonFile(label string) string { return "/Library/LaunchDaemons/" + label + ".plist" }

func launchctl(args ...string) error {
	out, err := exec.Command("/bin/launchctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launchctl %s: %w: %s", args[0], err, bytes.TrimSpace(out))
	}
	return nil
}

// Stop ends a daemon and waits until it is gone. It has to run as root.
func Stop(label string) error {
	target := "system/" + label
	if launchctl("print", target) != nil {
		return nil // not loaded
	}
	err := launchctl("bootout", target)
	for range 100 {
		if launchctl("print", target) != nil {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.Join(errors.New(label+" does not stop"), err)
}

// Start loads a daemon that has a description. It has to run as root.
func Start(label string) (err error) {
	target := "system/" + label
	launchctl("enable", target) // somebody may have turned it off
	for range 10 {
		if err = launchctl("bootstrap", "system", DaemonFile(label)); err == nil {
			return nil
		}
		time.Sleep(500 * time.Millisecond) // it may still be ending
	}
	return err
}

// Wake runs a daemon that has a description, whether it is loaded or not. It
// has to run as root.
func Wake(label string) error {
	if target := "system/" + label; launchctl("print", target) == nil {
		return launchctl("kickstart", target)
	}
	return Start(label)
}

// Install replaces a daemon and starts it. It has to run as root.
func (j Job) Install() error {
	if err := Stop(j.Label); err != nil {
		return err
	}
	file := DaemonFile(j.Label)
	os.Remove(file)
	// launchd refuses files that others can write.
	if err := os.WriteFile(file, []byte(j.Plist()), 0o644); err != nil {
		return err
	}
	return Start(j.Label)
}

// Remove stops and deletes a daemon. It has to run as root.
func Remove(label string) error {
	err := Stop(label)
	if rerr := os.Remove(DaemonFile(label)); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
		err = errors.Join(err, rerr)
	}
	return err
}
