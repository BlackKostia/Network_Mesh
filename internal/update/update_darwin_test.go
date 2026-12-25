package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRelaunch(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "it's a log")
	// 999999 is no process, and the app does not exist, so open fails.
	c := exec.Command("/bin/sh", "-c", relaunch([]string{"/bin/echo", "a 'b' $c"}, log, 999999, "/no such.app", []string{"-dir", "x"}))
	if err := c.Run(); err == nil {
		t.Error("opened an app that is not there")
	}
	if b, _ := os.ReadFile(log); string(b) != "a 'b' $c\n" {
		t.Errorf("got %q", b)
	}
}
