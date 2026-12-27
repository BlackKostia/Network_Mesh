package main

import (
	"regexp"
	"strings"
	"testing"
)

// The window shows both files, and by the start of a line it knows which system
// the line is about. So they must say the same, line by line.
func TestChanges(t *testing.T) {
	system := regexp.MustCompile(`^- ((?:Windows|Linux|macOS|Android)(?:(?:, | і | and )(?:Windows|Linux|macOS|Android))*): `)
	read := func(text string) (names []string, lines [][]string) {
		for _, l := range strings.Split(text, "\n") {
			if name, ok := strings.CutPrefix(l, "## "); ok {
				names, lines = append(names, name), append(lines, nil)
			} else if strings.HasPrefix(l, "- ") && len(lines) > 0 {
				of := ""
				if m := system.FindStringSubmatch(l); m != nil {
					of = strings.ReplaceAll(m[1], " і ", " and ")
				}
				lines[len(lines)-1] = append(lines[len(lines)-1], of)
			}
		}
		return names, lines
	}
	uk, ukLines := read(changesUK)
	en, enLines := read(changesEN)
	if len(uk) != len(en) || len(uk) < 30 {
		t.Fatalf("CHANGELOG.md has %d versions, CHANGELOG.en.md has %d", len(uk), len(en))
	}
	for i := range uk {
		if uk[i] != en[i] && !(uk[i] == "Наступна версія" && en[i] == "Next version") {
			t.Errorf("%q is %q in CHANGELOG.en.md", uk[i], en[i])
		}
		if len(ukLines[i]) != len(enLines[i]) {
			t.Errorf("%s: %d changes in CHANGELOG.md, %d in CHANGELOG.en.md", uk[i], len(ukLines[i]), len(enLines[i]))
			continue
		}
		for j, of := range ukLines[i] {
			if of != enLines[i][j] {
				t.Errorf("%s, change %d: about %q in CHANGELOG.md, about %q in CHANGELOG.en.md", uk[i], j+1, of, enLines[i][j])
			}
		}
	}
}
