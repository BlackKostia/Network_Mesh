package programs

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// iconReader returns what reads an icon by the name that a .desktop file has.
func iconReader() func(string) (string, []byte) {
	themes := iconThemes()
	return func(name string) (string, []byte) {
		file := findIcon(name, themes)
		kind := map[string]string{".png": "image/png", ".svg": "image/svg+xml"}[strings.ToLower(filepath.Ext(file))]
		if i, err := os.Stat(file); kind == "" || err != nil || !i.Mode().IsRegular() || i.Size() > maxIcon {
			return "", nil
		}
		b, _ := os.ReadFile(file)
		return kind, b
	}
}

func iconRoots() []string {
	out := []string{filepath.Join(os.Getenv("HOME"), ".icons")}
	for _, d := range menuDirs() {
		out = append(out, filepath.Join(d, "icons"))
	}
	return out
}

// iconSizes are the folders of a theme, best first. Themes put the size before
// or after the kind.
var iconSizes = []string{"64x64", "64", "48x48", "48", "scalable", "96x96", "96", "128x128", "128", "256x256", "256", "512x512", "32x32", "32"}

func findIcon(name string, themes []string) string {
	if filepath.IsAbs(name) {
		return name
	}
	if e := filepath.Ext(name); e == ".png" || e == ".svg" || e == ".xpm" {
		name = strings.TrimSuffix(name, e)
	}
	if name != filepath.Base(name) {
		return ""
	}
	roots := iconRoots()
	for _, theme := range themes {
		for _, size := range iconSizes {
			for _, root := range roots {
				for _, dir := range []string{filepath.Join(size, "apps"), filepath.Join("apps", size)} {
					for _, ext := range []string{".png", ".svg"} {
						if f := filepath.Join(root, theme, dir, name+ext); isFile(f) {
							return f
						}
					}
				}
			}
		}
	}
	for _, d := range menuDirs() {
		for _, ext := range []string{".png", ".svg"} {
			if f := filepath.Join(d, "pixmaps", name+ext); isFile(f) {
				return f
			}
		}
	}
	return ""
}

func isFile(f string) bool {
	i, err := os.Stat(f)
	return err == nil && i.Mode().IsRegular()
}

// iconThemes lists the theme of the desktop with those that it builds on.
func iconThemes() (out []string) {
	schema := "org.gnome.desktop.interface"
	switch desktop := strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP")); {
	case strings.Contains(desktop, "cinnamon"):
		schema = "org.cinnamon.desktop.interface"
	case strings.Contains(desktop, "mate"):
		schema = "org.mate.interface"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	b, _ := exec.CommandContext(ctx, "gsettings", "get", schema, "icon-theme").Output()
	add := func(name string) {
		if name != "" && name == filepath.Base(name) && name != "hicolor" && !slices.Contains(out, name) && len(out) < 20 {
			out = append(out, name)
		}
	}
	add(strings.Trim(strings.TrimSpace(string(b)), "'"))
	for i := 0; i < len(out); i++ {
		for _, root := range iconRoots() {
			for _, name := range strings.Split(inherits(filepath.Join(root, out[i], "index.theme")), ",") {
				add(strings.TrimSpace(name))
			}
		}
	}
	add("Adwaita")
	return append(out, "hicolor")
}

func inherits(file string) string {
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer f.Close()
	for s := bufio.NewScanner(f); s.Scan(); {
		if v, ok := strings.CutPrefix(s.Text(), "Inherits="); ok {
			return v
		}
	}
	return ""
}
