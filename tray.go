//go:build !headless

package main

import (
	"fmt"
	"slices"
	"time"

	"fyne.io/systray"

	"network-mesh/internal/engine"
	"network-mesh/internal/lang"
	"network-mesh/internal/vpn"
)

const (
	trayNetworks = 20 // menu entries prepared for networks
	trayModes    = 12 // and for modes
)

// runTray shows the tray icon with a menu that turns networks on and off.
func runTray(w *window) {
	startTray(w, func() {
		systray.SetTooltip("Netmost")
		if trayTap {
			systray.SetOnTapped(func() { go w.toggleMini() })
		}
		go trayMenu(w)
	})
}

type netItem struct {
	item *systray.MenuItem
	id   string
	on   bool
	vpn  bool // of another program
}

type trayNet struct {
	id, name string
	on, vpn  bool
}

func trayMenu(w *window) {
	text := trayText[lang.System()] // until the engine answers
	open := systray.AddMenuItem(text["open"], "")
	mini := systray.AddMenuItem(text["mini"], "")
	sites := systray.AddMenuItem(text["sites"], "") // only says so
	sites.Disable()
	sites.Hide()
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
	apply := make(chan int)
	var modes [trayModes]netItem
	for i := range modes {
		modes[i].item = systray.AddMenuItem("", "")
		modes[i].item.Hide()
		go func() {
			for range modes[i].item.ClickedCh {
				apply <- i
			}
		}()
	}
	systray.AddSeparator()
	quit := systray.AddMenuItem(text["quit"], "")

	last, look := "", lookOn
	update := func() {
		var s engine.State
		if w.call("GET", "state", nil, &s) != nil {
			return
		}
		l := w.vpns.Load()
		if next := trayLook(s, l != nil && slices.ContainsFunc(l.VPNs, func(v vpn.VPN) bool { return v.On })); next != look {
			look = next
			showLook(look)
		}
		text = trayText[s.Settings.Language]
		on, fixed, key := 0, 0, s.Settings.Language
		var list []trayNet
		for _, p := range s.Profiles {
			if p.State == "on" {
				on++
			}
			list = append(list, trayNet{p.ID, p.Name, p.Enabled, false})
		}
		if l != nil {
			for _, v := range l.VPNs {
				if v.On {
					on++
				}
				if v.Fixed {
					fixed++
				} else {
					list = append(list, trayNet{v.ID, v.Name, v.On, true})
				}
			}
		}
		key += fmt.Sprint(list, on, fixed, s.Visits.From != "")
		for _, m := range s.Modes {
			key += "|" + m.ID + " " + m.Name
		}
		if key == last {
			return
		}
		last = key
		open.SetTitle(text["open"])
		mini.SetTitle(text["mini"])
		quit.SetTitle(text["quit"])
		tip := "Netmost. " + fmt.Sprintf(text["status"], on, len(list)+fixed)
		if sites.SetTitle(text["sites"]); s.Visits.From != "" {
			sites.Show()
			tip += ". " + text["sites"]
		} else {
			sites.Hide()
		}
		systray.SetTooltip(tip)
		for i := range nets {
			n := &nets[i]
			if i >= len(list) {
				n.item.Hide()
				continue
			}
			p := list[i]
			n.id, n.on, n.vpn = p.id, p.on, p.vpn
			n.item.SetTitle(p.name)
			if p.on {
				n.item.Check()
			} else {
				n.item.Uncheck()
			}
			n.item.Show()
		}
		for i := range modes {
			if i >= len(s.Modes) {
				modes[i].item.Hide()
				continue
			}
			modes[i].id = s.Modes[i].ID
			modes[i].item.SetTitle(fmt.Sprintf(text["mode"], s.Modes[i].Name))
			modes[i].item.Show()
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
		case <-mini.ClickedCh:
			go w.toggleMini()
		case <-quit.ClickedCh:
			go w.askQuit()
		case i := <-apply:
			go w.applyMode(modes[i].id) // can ask for a password
		case i := <-clicks:
			if n := nets[i]; n.vpn {
				go w.setVPN(n.id, !n.on)
				continue
			}
			var out struct{}
			w.call("POST", "profile/enable", map[string]any{"id": nets[i].id, "enabled": !nets[i].on}, &out)
		}
	}
}
