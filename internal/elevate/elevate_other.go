//go:build !windows && !darwin

package elevate

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Run runs exe as root and returns what it prints.
func Run(exe string, args ...string) (string, error) {
	if _, err := exec.LookPath("pkexec"); err != nil {
		return "", errors.New("pkexec is not installed")
	}
	c := exec.Command("pkexec", append([]string{exe}, args...)...)
	var out, msg bytes.Buffer
	c.Stdout, c.Stderr = &out, &msg
	err := c.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) && (ee.ExitCode() == 126 || ee.ExitCode() == 127) {
		if strings.Contains(msg.String(), "agent") {
			return "", errors.New("this desktop has no password prompt")
		}
		return "", ErrDeclined
	}
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(msg.String()))
	}
	return out.String(), nil
}

// Report is not needed: Run reads what the program prints.
func Report(error) {}

// Output takes what the administrator's part has for Run.
var Output = os.Stdout
