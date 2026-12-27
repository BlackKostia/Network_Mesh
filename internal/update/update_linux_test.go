package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A package that is needed may be gone from the archive, or be there only
// after the lists are new.
func TestAptScript(t *testing.T) {
	for _, c := range []struct{ name, works, calls string }{
		{"at once", "true", "install"},
		{"with new lists", `[ -e updated ]`, "install update install"},
		{"without the recommended", `[ "$norec" ]`, "install update install install"},
		{"never", "false", "install update install install"},
	} {
		dir := t.TempDir()
		apt := `#!/bin/sh
echo "$1" >>calls
[ "$1" = update ] && { touch updated; exit 100; } # one of the sources is broken
case "$*" in *--no-install-recommends*) norec=1;; esac
case "$*" in *new.deb) ;; *) exit 9;; esac
` + c.works + "\n"
		if err := os.WriteFile(filepath.Join(dir, "apt-get"), []byte(apt), 0o755); err != nil {
			t.Fatal(err)
		}
		gone := filepath.Join(dir, "gone")
		os.Mkdir(gone, 0o700)
		cmd := exec.Command("sh", "-c", aptScript, "sh", "new.deb", gone)
		cmd.Dir, cmd.Env = dir, append(os.Environ(), "PATH="+dir+":/usr/bin:/bin")
		err := cmd.Run()
		b, _ := os.ReadFile(filepath.Join(dir, "calls"))
		if got := strings.Join(strings.Fields(string(b)), " "); got != c.calls || (err == nil) != (c.name != "never") {
			t.Errorf("%s: %q, %v", c.name, got, err)
		}
		if _, err := os.Stat(gone); err == nil {
			t.Errorf("%s: the folder is left", c.name)
		}
	}
	if !fetchRE.MatchString("Err:1 http://archive\nE: Failed to fetch http://x  404\nE: Unable to fetch some archives, maybe run apt-get update or try with --fix-missing?") {
		t.Error("the error is not recognized")
	}
}
