//go:build !headless

package main

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestClockCorner(t *testing.T) {
	for _, c := range []struct {
		name string
		area windows.Rect
		w, h int32
		x, y int32
	}{
		{"taskbar below", windows.Rect{Right: 1920, Bottom: 1040}, 380, 560, 1526, 466},
		{"scale of 150%", windows.Rect{Right: 1920, Bottom: 1008}, 570, 840, 1336, 154},
		{"taskbar above", windows.Rect{Top: 40, Right: 1920, Bottom: 1080}, 380, 560, 1526, 54},
		{"taskbar at the left", windows.Rect{Left: 60, Right: 1920, Bottom: 1080}, 380, 560, 74, 506},
		{"a low screen", windows.Rect{Right: 1024, Bottom: 500}, 380, 560, 630, 0},
	} {
		if x, y := clockCorner(c.area, c.w, c.h, 14); x != c.x || y != c.y {
			t.Errorf("%s: %d, %d", c.name, x, y)
		}
	}
}
