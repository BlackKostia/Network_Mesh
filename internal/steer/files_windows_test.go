package steer

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPaths(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe = Real(exe)
	me := uint32(os.Getpid())
	if got := Path(me); !strings.EqualFold(got, exe) {
		t.Errorf("path %q, want %q", got, exe)
	}
	if got := pathOfOther(me); !strings.EqualFold(got, exe) {
		t.Errorf("path of another %q, want %q", got, exe)
	}
	dir := filepath.Join(Real(t.TempDir()), "a long name of a folder")
	file := filepath.Join(dir, "a long name of a program.exe")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(filepath.Dir(dir), "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, dir).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	b := make([]uint16, 1000)
	p, _ := windows.UTF16PtrFromString(file)
	if _, err := windows.GetShortPathName(p, &b[0], 1000); err != nil {
		t.Fatal(err)
	}
	short := windows.UTF16ToString(b)
	for _, other := range []string{file, short, filepath.Join(link, filepath.Base(file))} {
		if got := Real(other); got != file {
			t.Errorf("%q is %q, want %q", other, got, file)
		}
	}
	if gone := filepath.Join(link, "gone", "x.exe"); Real(gone) != filepath.Join(dir, "gone", "x.exe") {
		t.Errorf("a file that is not there: %q", Real(gone))
	}
	w := NewWatch(filepath.Join(link, filepath.Base(file)))
	defer w.Close()
	for _, want := range []string{file, short} {
		if l := w.Files(); !slices.ContainsFunc(l, func(f string) bool { return strings.EqualFold(f, want) }) {
			t.Errorf("%q is not in %q", want, l)
		}
	}
}
