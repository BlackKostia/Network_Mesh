package lang

import (
	"slices"
	"testing"
)

func TestLanguages(t *testing.T) {
	for tag, want := range map[string]string{"uk": "uk", "uk-UA": "uk", "uk_UA.UTF-8": "uk", "UK-ua": "uk", "en_GB": "en", "de-DE": "", "ukx": "", "": "", "C": ""} {
		if got := Known(tag); got != want {
			t.Errorf("Known(%q) = %q, want %q", tag, got, want)
		}
	}
	for header, want := range map[string]string{"uk-UA,uk;q=0.9,en;q=0.8": "uk", "pl,uk;q=0.8,en;q=0.5": "uk", "de": "en", "": "en", "en-US,en;q=0.9,uk;q=0.8": "en"} {
		if got := Accepted(header); got != want {
			t.Errorf("Accepted(%q) = %q, want %q", header, got, want)
		}
	}
	if !slices.Contains(All, System()) {
		t.Errorf("System() = %q", System())
	}
}
