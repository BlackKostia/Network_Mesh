//go:build !headless

package main

import (
	"fmt"
	goruntime "runtime"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	minWidth, minHeight   = 760, 520
	miniWidth, miniHeight = 380, 560
	// miniEdge leaves room for the taskbar, whose size Wails does not tell.
	miniEdge, miniBar = 14, 56
)

// toggleMini shows the small window by the clock or hides it. Wails has only
// one window, so it is the usual one with another size and another page.
func (w *window) toggleMini() {
	if w.ctx == nil {
		return
	}
	if w.mini.Load() {
		w.hideMini()
		return
	}
	// A click on the icon takes the focus away, which has just hidden it.
	if time.Since(time.UnixMilli(w.miniLeft.Load())) < 500*time.Millisecond {
		return
	}
	w.miniChange.Lock()
	defer w.miniChange.Unlock()
	if w.mini.Load() {
		return // another click was faster
	}
	w.saveSize()
	w.mini.Store(true)
	w.tellMini()
	if openMini(w.ctx) {
		return
	}
	runtime.WindowHide(w.ctx)
	runtime.WindowUnminimise(w.ctx)
	runtime.WindowUnmaximise(w.ctx)
	runtime.WindowSetMinSize(w.ctx, miniWidth, miniHeight-200)
	runtime.WindowSetSize(w.ctx, miniWidth, miniHeight)
	runtime.WindowSetAlwaysOnTop(w.ctx, true)
	w.placeMini()
	runtime.WindowShow(w.ctx)
	w.placeMini() // some window managers place a window when it appears
}

func (w *window) placeMini() {
	screens, err := runtime.ScreenGetAll(w.ctx)
	if err != nil {
		return
	}
	for _, s := range screens {
		if s.IsCurrent || len(screens) == 1 {
			y := max(0, s.Size.Height-miniHeight-miniBar)
			if goruntime.GOOS == "darwin" {
				y = miniBar // the icons are at the top
			}
			runtime.WindowSetPosition(w.ctx, max(0, s.Size.Width-miniWidth-miniEdge), y)
			return
		}
	}
}

func (w *window) hideMini() {
	if w.mini.Load() {
		w.miniLeft.Store(time.Now().UnixMilli())
		runtime.WindowHide(w.ctx)
		w.leaveMini()
	}
}

// leaveMini makes the window the usual one again, shown or not. It is maximised
// only when it is shown, because Windows shows a window that is maximised.
func (w *window) leaveMini() {
	w.miniChange.Lock()
	defer w.miniChange.Unlock()
	if !w.mini.CompareAndSwap(true, false) {
		return
	}
	size := loadSize(w.target.Dir)
	w.tellMini()
	w.maximise.Store(size.Max)
	if closeMini(w.ctx, size) {
		return
	}
	runtime.WindowSetAlwaysOnTop(w.ctx, false)
	runtime.WindowSetSize(w.ctx, size.Width, size.Height)
	runtime.WindowSetMinSize(w.ctx, minWidth, minHeight)
	runtime.WindowCenter(w.ctx)
}

func (w *window) tellMini() {
	runtime.WindowExecJS(w.ctx, fmt.Sprintf("setMini(%v)", w.mini.Load()))
}
