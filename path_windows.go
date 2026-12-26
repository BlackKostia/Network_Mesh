package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Some programs spoil PATH, and then not even Windows' own programs are found:
// ssh, ping, icacls, explorer. Their folders go to the end of it.
func init() { os.Setenv("PATH", withSystem(os.Getenv("PATH"))) }

func withSystem(path string) string {
	root, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return path
	}
	system := filepath.Join(root, "System32")
	have := map[string]bool{}
	for _, dir := range filepath.SplitList(path) {
		have[strings.ToLower(filepath.Clean(dir))] = true
	}
	for _, dir := range []string{system, root, filepath.Join(system, "OpenSSH"), filepath.Join(system, "WindowsPowerShell", "v1.0")} {
		if !have[strings.ToLower(dir)] {
			path = strings.TrimSuffix(path, ";") + ";" + dir
		}
	}
	return strings.TrimPrefix(path, ";")
}

// findProgram looks for a program of Windows where commands are found and where
// installers register theirs.
func findProgram(name string) string {
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		k, err := registry.OpenKey(root, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\`+name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		path, _, _ := k.GetStringValue("")
		k.Close()
		if path, err = registry.ExpandString(strings.Trim(path, `"`)); err == nil {
			if i, err := os.Stat(path); err == nil && !i.IsDir() {
				return path
			}
		}
	}
	return ""
}
