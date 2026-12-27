package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A repeated key would silently replace the first text.
func TestTexts(t *testing.T) {
	b, err := os.ReadFile("ui/i18n.js")
	if err != nil {
		t.Fatal(err)
	}
	uk, en, ok := strings.Cut(string(b), "\n  en: {")
	if !ok {
		t.Fatal("no English texts")
	}
	key := regexp.MustCompile(`(?m)(?:^\s+|", )([a-zA-Z_0-9]+): "`)
	seen := [2]map[string]bool{{}, {}}
	for i, part := range []string{uk, en} {
		for _, k := range key.FindAllStringSubmatch(part, -1) {
			if seen[i][k[1]] {
				t.Errorf("%s is there twice", k[1])
			}
			seen[i][k[1]] = true
		}
	}
	for k := range seen[0] {
		if !seen[1][k] {
			t.Errorf("%s has no English text", k)
		}
	}
	// A text that is missing shows its key instead.
	files, _ := filepath.Glob("ui/*.js")
	used := regexp.MustCompile(`\bt\((?:[^()"]*\? )?"([a-zA-Z_0-9]+)"(?: : "([a-zA-Z_0-9]+)")?[,)]`)
	n := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range used.FindAllStringSubmatch(string(b), -1) {
			for _, k := range m[1:] {
				if n++; k != "" && !seen[0][k] {
					t.Errorf("%s: there is no text %s", f, k)
				}
			}
		}
	}
	if n < 300 {
		t.Errorf("only %d uses of texts", n)
	}
	if len(seen[0]) < 300 || len(seen[0]) != len(seen[1]) {
		t.Errorf("%d and %d texts", len(seen[0]), len(seen[1]))
	}
}
