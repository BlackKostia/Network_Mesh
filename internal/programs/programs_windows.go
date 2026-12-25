package programs

import (
	"cmp"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/windows/registry"

	"network-mesh/internal/config"
	"network-mesh/internal/engine"
)

// Full is false: Windows cannot give one program a network of its own without
// a driver, so the program gets a proxy.
const Full = false

// CanShortcut reports whether Shortcut works on this system.
const CanShortcut = false

func start(dir, id string, args []string) (*exec.Cmd, error) {
	l, err := connect(dir)
	if err != nil {
		return nil, err
	}
	defer l.c.Close()
	ans, err := l.ask(engine.Ask{Program: id, Proxy: true})
	if err != nil {
		return nil, err
	}
	words := args
	if len(words) == 0 {
		if words, err = Split(ans.Program.Command); err != nil {
			return nil, err
		}
	}
	path, err := exec.LookPath(words[0])
	if err != nil {
		return nil, &config.Error{Code: "no_program", Detail: words[0]}
	}
	extra, err := browserArgs(familyOf(path), profileDir(dir, ans.Program.ID), ans.Proxy)
	if err != nil {
		return nil, err
	}
	c := exec.Command(path, append(extra, words[1:]...)...)
	c.Env = proxyEnv(os.Environ(), ans.Proxy)
	return c, nil
}

// Run starts the program of a rule and waits for it to end.
func Run(dir, id string, o Options, ready func()) (int, error) {
	c, err := start(dir, id, o.Args)
	if err != nil {
		return 0, err
	}
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Start(); err != nil {
		return 0, err
	}
	ready()
	c.Wait()
	return c.ProcessState.ExitCode(), nil
}

// Start starts the program of a rule from the window and does not wait for it.
func Start(_, dir, id string, _ bool) error {
	c, err := start(dir, id, nil)
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

func Inside(string, string, []string) error { return ErrNoEngine }

// Reporter is only needed where Start runs another process.
func Reporter() (func(), func(error)) { return func() {}, func(error) {} }

func Shortcut(string, string, string, string, bool) error { return nil }
func Shortcuts() []string                                 { return []string{} }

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
			a := App{Name: name, Command: `"` + path + `"`}
			if _, err := os.Stat(path); err == nil && !slices.ContainsFunc(out, func(o App) bool { return strings.EqualFold(o.Command, a.Command) }) {
				out = append(out, a)
			}
		}
	}
	slices.SortFunc(out, func(a, b App) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

var browserNames = map[string]string{"chrome": "Google Chrome", "msedge": "Microsoft Edge", "firefox": "Firefox", "brave": "Brave", "opera": "Opera", "vivaldi": "Vivaldi"}
