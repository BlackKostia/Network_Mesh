package programs

import (
	"bufio"
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func dataHome() string {
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return d
	}
	return filepath.Join(os.Getenv("HOME"), ".local", "share")
}

// menuDirs are the folders in which programs describe themselves.
func menuDirs() []string {
	dirs := append([]string{dataHome()}, filepath.SplitList(cmp.Or(os.Getenv("XDG_DATA_DIRS"), "/usr/local/share:/usr/share"))...)
	return append(dirs, "/var/lib/flatpak/exports/share", filepath.Join(dataHome(), "flatpak/exports/share"), "/var/lib/snapd/desktop")
}

// Installed lists the programs of the application menu.
func Installed(lang string) []App {
	seen := map[string]bool{}
	out := []App{}
	for _, d := range menuDirs() {
		files, _ := filepath.Glob(filepath.Join(d, "applications", "*.desktop"))
		for _, f := range files {
			id := filepath.Base(f)
			if seen[id] || strings.HasPrefix(id, "network-mesh") {
				continue
			}
			seen[id] = true // the first one hides the others
			if a, ok := parseEntry(f, lang); ok && !slices.ContainsFunc(out, func(o App) bool { return o.Name == a.Name && o.Command == a.Command }) {
				out = append(out, a)
			}
		}
	}
	slices.SortFunc(out, func(a, b App) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

func parseEntry(file, lang string) (a App, ok bool) {
	f, err := os.Open(file)
	if err != nil {
		return a, false
	}
	defer f.Close()
	v := map[string]string{}
	in := false
	for s := bufio.NewScanner(f); s.Scan(); {
		line := strings.TrimSpace(s.Text())
		if strings.HasPrefix(line, "[") {
			in = line == "[Desktop Entry]"
			continue
		}
		if k, val, ok := strings.Cut(line, "="); ok && in {
			v[strings.TrimSpace(k)] = strings.TrimSpace(val)
		}
	}
	a = App{Name: cmp.Or(v["Name["+lang+"]"], v["Name"]), Command: cleanExec(v["Exec"])}
	a.Find = strings.TrimSpace(strings.Join([]string{v["Name"], v["GenericName"], v["GenericName["+lang+"]"], v["Keywords"], v["Keywords["+lang+"]"]}, " "))
	a.icon = v["Icon"]
	a.Browser = slices.Contains(strings.Split(v["Categories"], ";"), "WebBrowser")
	// A program for the terminal has no window of its own to start in.
	return a, a.Name != "" && a.Command != "" && v["Type"] == "Application" && v["NoDisplay"] != "true" && v["Hidden"] != "true" && v["Terminal"] != "true"
}

// cleanExec removes the places for files and addresses, such as %U.
func cleanExec(s string) string {
	var out []string
	for _, w := range strings.Fields(s) {
		if len(w) == 2 && w[0] == '%' && w != "%%" || w == "@@" || w == "@@u" {
			continue
		}
		out = append(out, strings.ReplaceAll(w, "%%", "%"))
	}
	return strings.Join(out, " ")
}

func shortcutFile(id string) string {
	return filepath.Join(dataHome(), "applications", "network-mesh-"+id+".desktop")
}

// Shortcut puts a rule into the application menu or takes it out.
func Shortcut(exe, dir, id, name string, on bool) error {
	file := shortcutFile(id)
	if !on {
		err := os.Remove(file)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	clean := strings.NewReplacer("\n", " ", "\r", " ", `\`, `\\`)
	quote := func(s string) string {
		// Two levels: the value of the entry, and the command line in it.
		s = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", "$", `\$`, "%", "%%").Replace(s)
		return strings.ReplaceAll(`"`+s+`"`, `\`, `\\`)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, []byte("[Desktop Entry]\nType=Application\nName="+clean.Replace(name)+"\nExec="+quote(exe)+" -dir "+quote(dir)+" run -menu "+quote(id)+"\nIcon=network-mesh\nCategories=Network;\n"), 0o644)
}

// Shortcuts lists the rules that are in the application menu.
func Shortcuts() []string {
	out := []string{}
	files, _ := filepath.Glob(shortcutFile("*"))
	for _, f := range files {
		id := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), "network-mesh-"), ".desktop")
		out = append(out, id)
	}
	return out
}

// CanShortcut reports whether Shortcut works on this system.
const CanShortcut = true
