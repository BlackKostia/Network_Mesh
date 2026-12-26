//go:build !headless

package main

import (
	"cmp"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"network-mesh/internal/config"
	"network-mesh/internal/engine"
)

var notifyText = map[string]map[string]string{
	"uk": {
		"lost": "Мережа «%s» від'єдналася", "back": "Мережа «%s» знову працює", "login": "Мережа «%s» просить увійти знову",
		"key": "Вхід у мережу «%s» закінчується %s", "bridge": "Міст «%s» не працює", "expired": "Час роботи моста «%s» вийшов, його вимкнено",
		"error": "Не вдалося підключити мережу «%s»", "file": "«%s» надсилає файл: %s. Його збережено.", "spare": "До «%s» тепер веде запасний шлях: %s", "main": "До «%s» знову веде основний шлях", "noway": "До «%s» не веде жоден шлях", "update": "Доступна нова версія %s. Її можна встановити у вікні програми.",
	},
	"en": {
		"lost": "Network “%s” disconnected", "back": "Network “%s” works again", "login": "Network “%s” asks you to sign in again",
		"key": "The sign-in to “%s” expires on %s", "bridge": "Bridge “%s” does not work", "expired": "The time of bridge “%s” is up, it is off now",
		"error": "Could not connect network “%s”", "file": "“%s” sent a file: %s. It is saved.", "spare": "“%s” is now reached through a spare way: %s", "main": "“%s” is reached the main way again", "noway": "No way leads to “%s”", "update": "Version %s is available. You can install it in the program's window.",
	},
}

// watcher turns changes of the state into notifications. Short interruptions
// are not worth one.
type watcher struct {
	was     map[string]string    // state that the user knows about
	since   map[string]time.Time // when a different state began
	seen    map[string]string    // that different state
	expires map[string]bool      // bridges that had a time limit
	keys    map[string]string    // day of the last reminder about a key
	files   map[string]bool      // that have arrived
}

func newWatcher() *watcher {
	return &watcher{map[string]string{}, map[string]time.Time{}, map[string]string{}, map[string]bool{}, map[string]string{}, map[string]bool{}}
}

// settled reports a state that has lasted, once.
func (w *watcher) settled(id, state string, now time.Time) (before string, changed bool) {
	known, ok := w.was[id]
	if !ok || known == state {
		w.was[id] = state
		delete(w.seen, id)
		return state, false
	}
	if w.seen[id] != state {
		w.seen[id], w.since[id] = state, now
	}
	if now.Sub(w.since[id]) < 10*time.Second {
		return known, false
	}
	w.was[id] = state
	delete(w.seen, id)
	return known, true
}

func bridgeName(b engine.BridgeState) string {
	switch {
	case b.Name != "":
		return b.Name
	case b.TargetHost != "":
		return b.TargetHost
	}
	return fmt.Sprint(b.Subnets)
}

func (w *watcher) look(s engine.State, now time.Time) (out []string) {
	text := notifyText[s.Settings.Language]
	say := func(key string, args ...any) { out = append(out, fmt.Sprintf(text[key], args...)) }
	for _, p := range s.Profiles {
		id := "p" + p.ID
		if !p.Enabled {
			delete(w.was, id)
			continue
		}
		if p.State == "on" && p.KeyEnds != nil && p.KeyEnds.Sub(now) < 7*24*time.Hour {
			if day := now.Format(time.DateOnly); w.keys[id] != day {
				w.keys[id] = day
				say("key", p.Name, p.KeyEnds.Local().Format("02.01"))
			}
		}
		state := p.State
		if state == "starting" || state == "stopping" || p.Offline {
			state = "lost"
			if _, ok := w.was[id]; !ok {
				continue // the first connection is still coming up
			}
		}
		before, changed := w.settled(id, state, now)
		switch {
		case !changed:
		case state == "on" && before == "lost":
			say("back", p.Name)
		case state == "lost" && before == "on":
			say("lost", p.Name)
		case state == "login", state == "error":
			say(state, p.Name)
		}
	}
	for _, f := range s.Files {
		if f.In && f.State == "done" && !w.files[f.ID] {
			w.files[f.ID] = true
			say("file", f.Device, f.Name)
		}
	}
	names := map[string]string{}
	for _, p := range s.Profiles {
		names[p.ID] = p.Name
	}
	for _, r := range s.Reserves {
		id := "r" + r.ID
		// A network that the user turned off is no news.
		if !r.Enabled || r.Active != 0 && r.Ways[0].State == "off" && !slices.ContainsFunc(s.Profiles, func(p engine.ProfileState) bool { return p.ID == r.Ways[0].Net && p.Enabled }) {
			delete(w.was, id)
			continue
		}
		before, changed := w.settled(id, fmt.Sprint(r.Active), now)
		switch {
		case !changed:
		case r.Active > 0:
			to := r.Ways[r.Active].Net
			say("spare", r.Name, cmp.Or(names[to], strings.TrimPrefix(to, config.SystemPrefix)))
		case r.Active == 0:
			say("main", r.Name)
		case before != "-1":
			say("noway", r.Name)
		}
	}
	for _, b := range s.Bridges {
		id := "b" + b.ID
		if w.expires[id] && !b.Enabled && b.Expires == nil {
			say("expired", bridgeName(b))
		}
		w.expires[id] = b.Expires != nil && !b.Expires.After(now.Add(10*time.Second))
		if !b.Enabled {
			delete(w.was, id)
			continue
		}
		state := "ok"
		if b.State == "error" {
			state = "error"
		}
		if _, changed := w.settled(id, state, now); changed && state == "error" {
			say("bridge", bridgeName(b))
		}
	}
	return out
}

func (w *window) notify(format string, args ...any) {
	id := fmt.Sprint("network-mesh-", time.Now().UnixNano())
	if err := runtime.SendNotification(w.ctx, runtime.NotificationOptions{ID: id, Title: "Network_Mesh", Body: fmt.Sprintf(format, args...)}); err != nil {
		log.Printf("notifications: %v", err)
	}
}

func (w *window) notifications() {
	if err := runtime.InitializeNotifications(w.ctx); err != nil {
		log.Printf("notifications: %v", err)
		return
	}
	// Only macOS asks the user. It takes no notifications before that.
	if _, err := runtime.RequestNotificationAuthorization(w.ctx); err != nil {
		log.Printf("notifications: %v", err)
	}
	runtime.OnNotificationResponse(w.ctx, func(r runtime.NotificationResult) {
		if r.Error == nil && r.Response.ActionIdentifier == "DEFAULT_ACTION" { // a click on the notification itself
			w.show()
		}
	})
	watch := newWatcher()
	for ; ; time.Sleep(2 * time.Second) {
		var s engine.State
		if w.call("GET", "state", nil, &s) != nil {
			continue
		}
		for _, m := range watch.look(s, time.Now()) {
			if s.Settings.Notify {
				w.notify("%s", m)
			}
		}
	}
}
