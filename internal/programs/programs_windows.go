package programs

import (
	"cmp"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/windows/registry"

	"network-mesh/internal/command"
)

func executable(name string) (string, error) { return exec.LookPath(name) }

func plainName(path string) string { return path }

// Installed lists the programs that have told Windows where they are.
func Installed(string) []App {
	out := []App{}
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
			path = strings.Trim(os.ExpandEnv(path), `"`)
			if err != nil || !strings.EqualFold(filepath.Ext(path), ".exe") {
				continue
			}
			name := strings.TrimSuffix(n, filepath.Ext(n))
			if nice := browserNames[strings.ToLower(name)]; nice != "" {
				name = nice
			}
			a := App{Name: name, Command: `"` + path + `"`, Browser: command.FamilyOf(path) != command.Other}
			if _, err := os.Stat(path); err == nil && !slices.ContainsFunc(out, func(o App) bool { return strings.EqualFold(o.Command, a.Command) }) {
				out = append(out, a)
			}
		}
	}
	slices.SortFunc(out, func(a, b App) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

var browserNames = map[string]string{"chrome": "Google Chrome", "msedge": "Microsoft Edge", "firefox": "Firefox", "brave": "Brave", "opera": "Opera", "vivaldi": "Vivaldi"}
