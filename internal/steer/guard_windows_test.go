package steer

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func init() {
	if to := os.Getenv("NM_GUARD_DIAL"); to != "" {
		c, err := net.DialTimeout("tcp", to, 3*time.Second)
		if err != nil {
			os.Exit(3)
		}
		c.Close()
		os.Exit(0)
	}
}

// TestGuard needs the administrator and the internet.
func TestGuard(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() || os.Getenv("NM_GUARD") == "" {
		t.Skip("set NM_GUARD as the administrator")
	}
	image, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	as := func(file string) string {
		c := exec.Command(file)
		c.Env = append(os.Environ(), "NM_GUARD_DIAL=1.1.1.1:80")
		switch err := c.Run(); {
		case err == nil:
			return "open"
		case c.ProcessState != nil && c.ProcessState.ExitCode() == 3:
			return "closed"
		default:
			return err.Error()
		}
	}
	defer Guard(nil)
	for _, name := range []string{"two", "UPPER", "a long name", "програма", "Програма один", "Ґанок Їжак", "Straße É"} {
		for _, dir := range []string{t.TempDir(), Real(t.TempDir())} {
			file := filepath.Join(dir, name, name+".exe")
			os.MkdirAll(filepath.Dir(file), 0o755)
			if err := os.WriteFile(file, image, 0o755); err != nil {
				t.Fatal(err)
			}
			if got := as(file); got != "open" {
				t.Errorf("%s without a guard: %s", file, got)
			}
			w := NewWatch(file)
			if err := Guard([]Guarded{{Files: w.Files()}}); err != nil {
				t.Fatal(err)
			}
			if got := as(file); got != "closed" {
				t.Errorf("%s with a guard: %s, %d files", file, got, len(w.Files()))
			}
			w.Close()
			if err := Guard(nil); err != nil {
				t.Fatal(err)
			}
			if got := as(file); got != "open" {
				t.Errorf("%s after the guard: %s", file, got)
			}
		}
	}
}
