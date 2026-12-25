package main

import (
	"os"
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
	if len(seen[0]) < 300 || len(seen[0]) != len(seen[1]) {
		t.Errorf("%d and %d texts", len(seen[0]), len(seen[1]))
	}
}
