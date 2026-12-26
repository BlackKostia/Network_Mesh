package programs

import (
	"cmp"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"network-mesh/internal/command"
)

// executable finds a program. In macOS that can be the folder of an app.
func executable(name string) (string, error) {
	if filepath.Ext(name) != ".app" {
		return exec.LookPath(name)
	}
	out, err := exec.Command("/usr/bin/plutil", "-extract", "CFBundleExecutable", "raw", "-o", "-", filepath.Join(name, "Contents", "Info.plist")).Output()
	if err != nil {
		return "", err
	}
	return exec.LookPath(filepath.Join(name, "Contents", "MacOS", strings.TrimSpace(string(out))))
}

// plainName spells the name of a browser as elsewhere: "Google Chrome" is
// google-chrome.
func plainName(path string) string {
	return strings.ReplaceAll(filepath.Base(path), " ", "-")
}

// Installed lists the apps in the folders for them.
func Installed(string) []App {
	out := []App{}
	home, _ := os.UserHomeDir()
	for _, dir := range []string{"/Applications", "/Applications/Utilities", filepath.Join(home, "Applications")} {
		apps, _ := filepath.Glob(filepath.Join(dir, "*.app"))
		for _, path := range apps {
			name := strings.TrimSuffix(filepath.Base(path), ".app")
			if name != "Network_Mesh" && name != "Safari" { // Safari takes no proxy of its own
				out = append(out, App{Name: name, Command: `"` + path + `"`, Browser: command.FamilyOf(plainName(name)) != command.Other, icon: path})
			}
		}
	}
	slices.SortFunc(out, func(a, b App) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

// iconReader returns what reads the icon of an app.
func iconReader() func(string) (string, []byte) {
	return func(app string) (string, []byte) {
		out, err := exec.Command("/usr/bin/plutil", "-extract", "CFBundleIconFile", "raw", "-o", "-", filepath.Join(app, "Contents", "Info.plist")).Output()
		name := filepath.Base(strings.TrimSpace(string(out)))
		if err != nil || name == "." {
			return "", nil
		}
		if filepath.Ext(name) != ".icns" {
			name += ".icns"
		}
		file := filepath.Join(app, "Contents", "Resources", name)
		if i, err := os.Stat(file); err != nil || !i.Mode().IsRegular() || i.Size() > 20<<20 {
			return "", nil
		}
		b, _ := os.ReadFile(file)
		return "image/png", pngOf(b)
	}
}

// CanShortcut reports whether Shortcut works on this system.
const CanShortcut = false

func Shortcut(string, string, string, string, bool) error { return nil }
func Shortcuts() []string                                 { return []string{} }
