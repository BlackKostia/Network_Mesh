//go:build !headless

package main

import (
	"encoding/json"

	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"network-mesh/internal/config"
)

// paper is the background of the page (--bg in ui/style.css). The window shows
// it until the page is there.
func paper(dark bool) *options.RGBA {
	if dark {
		return options.NewRGB(21, 25, 23)
	}
	return options.NewRGB(244, 245, 243)
}

// setTheme makes what the system draws of the window fit the page. chosen is
// "light", "dark", or empty for that of the system; dark is how the page looks.
func (w *window) setTheme(chosen string, dark bool) {
	w.sizeMu.Lock()
	defer w.sizeMu.Unlock()
	s := loadSize(w.target.Dir)
	if s.Theme == chosen && s.Dark == dark {
		return
	}
	applyTheme(w.ctx, chosen, dark)
	c := paper(dark)
	runtime.WindowSetBackgroundColour(w.ctx, c.R, c.G, c.B, c.A)
	s.Theme, s.Dark = chosen, dark
	if b, err := json.Marshal(s); err == nil {
		config.WriteFile(sizeFile(w.target.Dir), b)
	}
}
