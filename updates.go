//go:build !headless

package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"time"

	"network-mesh/internal/api"
	"network-mesh/internal/engine"
	"network-mesh/internal/update"
)

// checkUpdate looks for a new version now.
func (w *window) checkUpdate() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, err := update.Check(ctx, version, w.target.Exe)
	if err == nil {
		w.release.Store(r)
	}
	return err
}

// watchUpdates looks for a new version every few hours, if the user wants that.
func (w *window) watchUpdates() {
	time.Sleep(10 * time.Second) // the network comes first
	told := ""
	for {
		var s engine.State
		if w.call("GET", "state", nil, &s) == nil && s.Settings.Updates {
			if err := w.checkUpdate(); err != nil {
				log.Printf("looking for updates: %v", err)
			}
			if r := w.release.Load(); r != nil && r.Version != told {
				told = r.Version
				if s.Settings.Notify {
					w.notify(notifyText[s.Settings.Language]["update"], r.Version)
				}
			}
		}
		// By the clock on the wall: a computer that sleeps does not count.
		for last := time.Now().Round(0); time.Since(last).Abs() < 3*time.Hour; {
			time.Sleep(5 * time.Minute)
		}
	}
}

func (w *window) updateInfo() *api.Update {
	out := &api.Update{Version: version, Busy: w.updating.Load(), New: w.release.Load()}
	return out
}

// installUpdate replaces the program. If all goes well, it does not return,
// because the installer closes this process and opens the new version.
func (w *window) installUpdate() error {
	r := w.release.Load()
	if r == nil || !w.updating.CompareAndSwap(false, true) {
		return nil
	}
	defer w.updating.Store(false)
	// The window may have been open for days, and there is a newer one by now.
	if err := w.checkUpdate(); err != nil {
		log.Printf("looking for updates: %v", err)
	} else if last := w.release.Load(); last != nil && last.CanInstall {
		r = last
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	path, err := r.Download(ctx, filepath.Join(cache, "network-mesh", "update"))
	if err != nil {
		return err
	}
	return declined(r.Install(path, w.target.Exe, "-dir", w.target.Dir))
}
