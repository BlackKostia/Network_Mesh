//go:build !headless

package main

import (
	"fmt"
	goruntime "runtime"
	"time"

	"fyne.io/systray"

	"tailscale-many/internal/engine"
)

const trayNetworks = 20 // menu entries prepared for networks

var trayText = map[string]map[string]string{
	"uk": {"open": "Відкрити", "quit": "Вийти", "status": "Підключено мереж: %d з %d"},
	"en": {"open": "Open", "quit": "Quit", "status": "Networks connected: %d of %d"},
}

// runTray shows the tray icon with a menu that turns networks on and off.
func runTray(w *window) {
	goruntime.LockOSThread() // Windows delivers messages to the creating thread
	systray.Run(func() {
		systray.SetIcon(trayIcon)
		systray.SetTitle("Tailscale Many")
		systray.SetTooltip("Tailscale Many")
		systray.SetOnTapped(w.show)
		go trayMenu(w)
	}, nil)
}

type netItem struct {
	item *systray.MenuItem
	id   string
	on   bool
}

func trayMenu(w *window) {
	open := systray.AddMenuItem(trayText["uk"]["open"], "")
	systray.AddSeparator()
	clicks := make(chan int)
	var nets [trayNetworks]netItem
	for i := range nets {
		nets[i].item = systray.AddMenuItemCheckbox("", "", false)
		nets[i].item.Hide()
		go func() {
			for range nets[i].item.ClickedCh {
				clicks <- i
			}
		}()
	}
	systray.AddSeparator()
	quit := systray.AddMenuItem(trayText["uk"]["quit"], "")

	last := ""
	update := func() {
		var s engine.State
		if w.call("GET", "state", nil, &s) != nil {
			return
		}
		text := trayText[s.Settings.Language]
		on, key := 0, s.Settings.Language
		for _, p := range s.Profiles {
			if p.State == "on" {
				on++
			}
			key += fmt.Sprintf("|%s %s %v %d", p.ID, p.Name, p.Enabled, on)
		}
		if key == last {
			return
		}
		last = key
		open.SetTitle(text["open"])
		quit.SetTitle(text["quit"])
		systray.SetTooltip("Tailscale Many. " + fmt.Sprintf(text["status"], on, len(s.Profiles)))
		for i := range nets {
			n := &nets[i]
			if i >= len(s.Profiles) {
				n.item.Hide()
				continue
			}
			p := s.Profiles[i]
			n.id, n.on = p.ID, p.Enabled
			n.item.SetTitle(p.Name)
			if p.Enabled {
				n.item.Check()
			} else {
				n.item.Uncheck()
			}
			n.item.Show()
		}
	}

	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		update()
		select {
		case <-tick.C:
		case <-open.ClickedCh:
			w.show()
		case <-quit.ClickedCh:
			w.quit()
			return
		case i := <-clicks:
			var out struct{}
			w.call("POST", "profile/enable", map[string]any{"id": nets[i].id, "enabled": !nets[i].on}, &out)
		}
	}
}
