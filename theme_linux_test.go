//go:build !headless

package main

import "testing"

func TestDarkLook(t *testing.T) {
	for _, c := range []struct {
		portal uint32
		theme  string
		prefer bool
		want   bool
	}{
		{0, "Mint-Y-Aqua", false, false},
		{0, "Mint-Y-Dark-Aqua", false, true},
		{0, "Adwaita-dark", false, true},
		{0, "Adwaita", true, true},
		{1, "Adwaita", false, true},
		{2, "Yaru-dark", true, false},
	} {
		if got := darkLook(c.portal, c.theme, c.prefer); got != c.want {
			t.Errorf("%+v: got %v", c, got)
		}
	}
}
