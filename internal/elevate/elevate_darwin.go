package elevate

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// script shows the password prompt of the system. The command is its
// arguments, so nothing in them can change the script.
const script = `on run argv
	set cmd to ""
	repeat with a in argv
		set cmd to cmd & quoted form of a & " "
	end repeat
	set msg to "Network_Mesh needs administrator rights for this action."
	if user locale of (system info) starts with "uk" then set msg to "Для цієї дії Network_Mesh потрібні права адміністратора."
	do shell script cmd with prompt msg with administrator privileges without altering line endings
end run`

// Command returns the command that runs exe as root after the prompt.
func Command(exe string, args ...string) []string {
	return append([]string{"/usr/bin/osascript", "-e", script, exe}, args...)
}

// Declined reports whether the output of such a command says that the user
// closed the prompt.
func Declined(out string) bool { return strings.Contains(out, "(-128)") }

// Run runs exe as root and returns what it prints.
func Run(exe string, args ...string) (string, error) {
	line := append([]string{exe}, args...)
	if os.Geteuid() != 0 {
		line = Command(exe, args...)
	}
	c := exec.Command(line[0], line[1:]...)
	var out, msg bytes.Buffer
	c.Stdout, c.Stderr = &out, &msg
	err := c.Run()
	if err != nil && Declined(msg.String()) {
		return "", ErrDeclined
	}
	if err != nil {
		var ee *exec.ExitError
		if text := strings.TrimSpace(msg.String()); errors.As(err, &ee) && text != "" {
			return "", errors.New(text)
		}
		return "", fmt.Errorf("%s: %w", exe, err)
	}
	return out.String(), nil
}

// Report is not needed: Run reads what the program prints.
func Report(error) {}

// Output takes what the administrator's part has for Run.
var Output = os.Stdout
