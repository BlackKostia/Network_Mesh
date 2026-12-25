//go:build !headless

package main

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"tailscale-many/internal/api"
	"tailscale-many/internal/engine"
)

const appID = "tailscale-many-5f0c1d"

// window ties the engine to the desktop window.
type window struct {
	dir      string
	ui       fs.FS
	ctx      context.Context
	quitting atomic.Bool
	running  atomic.Pointer[running]
}

type running struct {
	m       *engine.Manager
	handler http.Handler
	close   func()
}

// runGUI opens the window. The UI talks to the engine through the window's
// in-process request handler, so nothing listens on the network for it.
func runGUI(dir string, ui fs.FS) error {
	w := &window{dir: dir, ui: ui}
	err := wails.Run(&options.App{
		Title:            "Tailscale Many",
		Width:            1120,
		Height:           740,
		MinWidth:         760,
		MinHeight:        520,
		BackgroundColour: options.NewRGB(244, 245, 243),
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId:               appID,
			OnSecondInstanceLaunch: func(options.SecondInstanceData) { w.show() },
		},
		AssetServer: &assetserver.Options{Handler: w},
		OnStartup: func(ctx context.Context) {
			w.ctx = ctx
			go w.start()
			go func() {
				// Without this, "keep running" would also ignore a system shutdown.
				ch := make(chan os.Signal, 1)
				signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
				<-ch
				w.quit()
			}()
		},
		OnBeforeClose: w.beforeClose,
		Linux:         &linux.Options{ProgramName: "tailscale-many"},
	})
	if r := w.running.Load(); r != nil {
		r.close()
	}
	return err
}

// start runs only after the single-instance check has passed. The directory
// can still be locked by "serve" mode, or briefly by a copy that is closing.
func (w *window) start() {
	var m *engine.Manager
	var closeAll func()
	var err error
	for range 12 {
		if m, closeAll, err = open(w.dir); !errors.Is(err, errRunning) {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err != nil {
		runtime.MessageDialog(w.ctx, runtime.MessageDialogOptions{
			Type: runtime.ErrorDialog, Title: "Tailscale Many", Message: err.Error(),
		})
		w.quit()
		return
	}
	w.running.Store(&running{m, api.Handler(m, w.ui, api.Host{
		OpenURL: func(u string) { runtime.BrowserOpenURL(w.ctx, u) },
		Quit:    w.quit,
	}), closeAll})
}

func (w *window) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	if run := w.running.Load(); run != nil {
		run.handler.ServeHTTP(rw, r)
	} else if r.URL.Path == "/api/state" {
		http.Error(rw, "starting", http.StatusServiceUnavailable) // the UI asks again
	} else {
		http.FileServerFS(w.ui).ServeHTTP(rw, r)
	}
}

func (w *window) quit() {
	w.quitting.Store(true)
	runtime.Quit(w.ctx)
}

func (w *window) show() {
	if w.ctx != nil {
		runtime.WindowUnminimise(w.ctx)
		runtime.Show(w.ctx)
		runtime.WindowShow(w.ctx)
	}
}

func (w *window) beforeClose(ctx context.Context) bool {
	run := w.running.Load()
	if w.quitting.Load() || run == nil || !run.m.Config().Settings.KeepRunning {
		return false
	}
	runtime.WindowHide(ctx)
	return true
}
