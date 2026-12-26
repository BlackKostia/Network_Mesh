package main

import (
	"os"
	"strings"
	"testing"
)

func TestWithSystem(t *testing.T) {
	for _, path := range []string{"", `C:\nowhere`, `%SystemRoot%\system32;C:\nowhere;`} {
		t.Setenv("PATH", withSystem(path))
		for _, name := range []string{"cmd.exe", "arp", "ping", "icacls", "explorer", "powershell", "mstsc.exe"} {
			if findProgram(name) == "" {
				t.Errorf("%q: no %s in %s", path, name, os.Getenv("PATH"))
			}
		}
		if again := withSystem(os.Getenv("PATH")); again != os.Getenv("PATH") {
			t.Errorf("%q grows to %q", os.Getenv("PATH"), again)
		}
		if path != "" && !strings.HasPrefix(os.Getenv("PATH"), strings.TrimSuffix(path, ";")) {
			t.Errorf("%q is not first in %q", path, os.Getenv("PATH"))
		}
	}
	if got := findProgram("network-mesh-no-such.exe"); got != "" {
		t.Error(got)
	}
}
