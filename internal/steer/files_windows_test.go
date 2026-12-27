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

// Whoever can turn a link in a user's folder must not choose programs of others.
func TestTurnedLink(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(folder(windows.FOLDERID_ProgramFiles), "Windows Defender")
	if _, err := os.Stat(other); err != nil {
		other = filepath.Join(folder(windows.FOLDERID_ProgramFiles), "Internet Explorer")
	}
	mine, link := filepath.Join(dir, "mine"), filepath.Join(dir, "link")
	if err := os.Mkdir(mine, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mine, "x.exe"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	turn := func(to string) {
		os.Remove(link)
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, to).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	turn(mine)
	path := filepath.Join(link, "x.exe")
	if !Stays(path) {
		t.Error("a link within the user's folder is refused")
	}
	w := NewWatch(path)
	defer w.Close()
	if l := w.Files(); !slices.ContainsFunc(l, func(f string) bool { return strings.EqualFold(f, Real(path)) }) {
		t.Errorf("%q is not in %q", Real(path), l)
	}
	turn(other)
	if Stays(path) {
		t.Errorf("%q leads to %q", path, Real(path))
	}
	for _, f := range w.Files() {
		if Under(other, f) || Under(other, Real(f)) && Real(f) != Real(path) {
			t.Errorf("%q is a program of others", f)
		}
	}
	if u := Real(dir); zone(dir) != zone(u) || zone(u) == "" {
		t.Errorf("%q is in %q, %q in %q", dir, zone(dir), u, zone(u))
	}
}
