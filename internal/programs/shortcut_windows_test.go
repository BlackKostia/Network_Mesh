package programs

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/windows"
)

func TestShortcut(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "дані програми")
	const id, other = "nmtestone", "nmtesttwo"
	defer func() {
		Shortcut(exe, dir, id, "", false)
		Shortcut(exe, dir, other, "", false)
	}()
	has := func(id string) bool { return slices.Contains(Shortcuts(), id) }
	for _, x := range []string{id, other} { // two with the same name
		if err := Shortcut(exe, dir, x, `Робочий: браузер`, true); err != nil {
			t.Fatal(err)
		}
	}
	if !has(id) || !has(other) {
		t.Fatalf("%v", Shortcuts())
	}
	menu, _ := menuDir()
	if _, err := os.Stat(filepath.Join(menu, "Робочий_ браузер.lnk")); err != nil {
		t.Error(err)
	}
	for file, of := range shortcuts() {
		if of != id {
			continue
		}
		withLink(func(l *link32) error {
			args, err := l.arguments(file)
			if want := windows.ComposeCommandLine([]string{"-dir", dir, "run", "-menu", id}); err != nil || args != want {
				t.Errorf("%q, want %q: %v", args, want, err)
			}
			return nil
		})
	}
	if err := Shortcut(exe, dir, id, "Another", true); err != nil {
		t.Fatal(err)
	}
	if files, _ := filepath.Glob(filepath.Join(menu, "*.lnk")); len(files) < 2 || !slices.Contains(files, filepath.Join(menu, "Another.lnk")) || !has(id) {
		t.Errorf("after a new name: %q", files)
	}
	if err := Shortcut(exe, dir, id, "", false); err != nil || has(id) || !has(other) {
		t.Errorf("after deleting one: %v %v", err, Shortcuts())
	}
}
