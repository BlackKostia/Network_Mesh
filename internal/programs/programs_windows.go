package programs

import (
	"cmp"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"network-mesh/internal/command"
)

func executable(name string) (string, error) { return exec.LookPath(name) }

func plainName(path string) string { return path }

// Installed lists the programs of the Start menu, and then those that have told
// Windows where they are.
func Installed(string) []App {
	out := []App{}
	seen := map[string]bool{} // files
	own, _ := os.Executable()
	add := func(a App, file string) {
		if !slices.ContainsFunc(out, func(o App) bool { return strings.EqualFold(o.Command, a.Command) }) {
			a.Browser = command.FamilyOf(file) != command.Other
			out = append(out, a)
			seen[strings.ToLower(file)] = true
		}
	}
	withLink(func(l *link32) error {
		for _, folder := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Programs, windows.FOLDERID_CommonPrograms} {
			dir, err := windows.KnownFolderPath(folder, 0)
			if err != nil {
				continue
			}
			filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || !strings.EqualFold(filepath.Ext(file), ".lnk") {
					return nil
				}
				if t, err := l.read(file); err == nil && isProgram(t.path) && !strings.EqualFold(t.path, own) {
					name := strings.TrimSuffix(d.Name(), filepath.Ext(file))
					add(App{Name: name, Command: strings.TrimSpace(`"` + t.path + `" ` + t.args), icon: t.icon}, t.path)
				}
				return nil
			})
		}
		return nil
	})
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		const paths = `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths`
		k, err := registry.OpenKey(root, paths, registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			continue
		}
		names, _ := k.ReadSubKeyNames(-1)
		k.Close()
		for _, n := range names {
			k, err := registry.OpenKey(root, paths+`\`+n, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			path, _, err := k.GetStringValue("")
			k.Close()
			if full, err := registry.ExpandString(path); err == nil {
				path = full
			}
			path = strings.Trim(path, `"`)
			if err != nil || !isProgram(path) || seen[strings.ToLower(path)] {
				continue
			}
			name := strings.TrimSuffix(n, filepath.Ext(n))
			if nice := browserNames[strings.ToLower(name)]; nice != "" {
				name = nice
			}
			add(App{Name: name, Command: `"` + path + `"`, icon: path + ",0"}, path)
		}
	}
	slices.SortFunc(out, func(a, b App) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

// notPrograms are installers, and the starters of sites that a browser shows as
// programs: those stay in the copy of the browser that runs already.
var notPrograms = regexp.MustCompile(`(?i)^(unins|uninst|msiexec|setup|install|maintenancetool|.*_proxy\.exe$)`)

func isProgram(path string) bool {
	if !strings.EqualFold(filepath.Ext(path), ".exe") || notPrograms.MatchString(filepath.Base(path)) {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

var browserNames = map[string]string{"chrome": "Google Chrome", "msedge": "Microsoft Edge", "firefox": "Firefox", "brave": "Brave", "opera": "Opera", "vivaldi": "Vivaldi"}
