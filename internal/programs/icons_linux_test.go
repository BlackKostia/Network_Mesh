package programs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIcons(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", home)
	t.Setenv("XDG_DATA_DIRS", home)
	put := func(name, text string) {
		t.Helper()
		f := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for id, icon := range map[string]string{"a": "mail", "b": filepath.Join(home, "own.svg"), "c": "../../secret", "d": "none", "e": filepath.Join(home, "secret.txt")} {
		put("applications/"+id+".desktop", "[Desktop Entry]\nType=Application\nName="+id+"\nExec="+id+"\nIcon="+icon+"\n")
	}
	put("icons/hicolor/256x256/apps/mail.png", "large")
	put("icons/hicolor/48x48/apps/mail.png", "good")
	put("own.svg", "<svg/>")
	put("secret.txt", "secret")
	put("secret.png", "secret")
	got := Icons("")
	if len(got) != 2 || got["a"] != "data:image/png;base64,Z29vZA==" || !strings.HasPrefix(got["b"], "data:image/svg+xml;base64,") {
		t.Errorf("%v", got)
	}
}
