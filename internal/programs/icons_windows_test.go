package programs

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestIcons(t *testing.T) {
	kind, b := iconReader()(filepath.Join(os.Getenv("SystemRoot"), "explorer.exe") + ",0")
	img, err := png.Decode(bytes.NewReader(b))
	if kind != "image/png" || err != nil {
		t.Fatalf("%q %v", kind, err)
	}
	seen := 0
	for y := range iconSize {
		for x := range iconSize {
			if _, _, _, a := img.At(x, y).RGBA(); a > 0 {
				seen++
			}
		}
	}
	if seen < 200 || seen == iconSize*iconSize {
		t.Errorf("%d points of the icon can be seen", seen)
	}
	apps, icons := Installed(""), Icons("")
	for _, a := range apps {
		t.Logf("%s  %s  browser %v, icon %d", a.Name, a.Command, a.Browser, len(icons[a.Command]))
		if a.Browser && icons[a.Command] == "" {
			t.Errorf("%s has no icon", a.Name)
		}
	}
	if len(apps) == 0 || len(icons) == 0 {
		t.Error("no programs")
	}
}
