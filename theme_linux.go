//go:build !headless

package main

/*
#cgo pkg-config: gtk+-3.0
#include <gtk/gtk.h>

extern void gtkLook(char *theme, int dark);

static int themeChosen = 0;    // 1 is light, 2 is dark, 0 is that of the system
static int themeSystem = 0;    // whether that is dark
static gboolean themeOwn = -1; // what the user has set for all GTK programs

static void themeTell(GtkSettings *s, GParamSpec *p, gpointer data) {
	char *name = NULL;
	g_object_get(s, "gtk-theme-name", &name, NULL);
	gtkLook(name ? name : "", themeOwn);
	g_free(name);
}

// The menus of lists and the file dialogs belong to GTK, not to the page.
static gboolean themeDraw(gpointer data) {
	GtkSettings *s = gtk_settings_get_default();
	if (!s) return G_SOURCE_REMOVE;
	if (themeOwn < 0) {
		g_object_get(s, "gtk-application-prefer-dark-theme", &themeOwn, NULL);
		g_signal_connect(s, "notify::gtk-theme-name", G_CALLBACK(themeTell), NULL);
		themeTell(s, NULL, NULL);
	}
	int v = GPOINTER_TO_INT(data);
	if (v < 4) themeChosen = v; else themeSystem = v - 4;
	g_object_set(s, "gtk-application-prefer-dark-theme", themeChosen == 2 || (themeChosen == 0 && themeSystem), NULL);
	return G_SOURCE_REMOVE;
}

static void themeSet(int chosen) { g_idle_add(themeDraw, GINT_TO_POINTER(chosen)); }
static void themeSetSystem(int dark) { g_idle_add(themeDraw, GINT_TO_POINTER(4 + dark)); }
*/
import "C"

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// The web view of Linux takes only GTK themes whose name ends in "-dark" for
// dark. That misses "Mint-Y-Dark-Aqua", and desktops that have the choice
// between light and dark apart from the theme. So the program looks itself.
var look struct {
	sync.Mutex
	portal uint32 // what the desktop says: 1 is dark, 2 is light, 0 is nothing
	theme  string
	prefer bool
	known  bool
}

const (
	portalSettings = "org.freedesktop.portal.Settings"
	portalLook     = "org.freedesktop.appearance"
	portalKey      = "color-scheme"
)

func darkLook(portal uint32, theme string, prefer bool) bool {
	switch portal {
	case 1:
		return true
	case 2:
		return false
	}
	return prefer || strings.Contains(strings.ToLower(theme), "dark")
}

func systemDark() *bool {
	look.Lock()
	defer look.Unlock()
	if !look.known {
		return nil
	}
	dark := darkLook(look.portal, look.theme, look.prefer)
	return &dark
}

func tellGTK() {
	if d := systemDark(); d != nil {
		v := C.int(0)
		if *d {
			v = 1
		}
		C.themeSetSystem(v)
	}
}

//export gtkLook
func gtkLook(theme *C.char, prefer C.int) {
	look.Lock()
	look.theme, look.prefer, look.known = C.GoString(theme), prefer != 0, true
	look.Unlock()
	tellGTK()
}

func setPortal(v dbus.Variant) {
	inner, ok := v.Value().(dbus.Variant) // the old call wraps the value twice
	if ok {
		v = inner
	}
	n, ok := v.Value().(uint32)
	if !ok {
		return
	}
	look.Lock()
	look.portal = n
	look.Unlock()
	tellGTK()
}

var watchLook sync.Once

// applyTheme follows the choice in everything that GTK draws.
func applyTheme(ctx context.Context, chosen string, dark bool) {
	watchLook.Do(func() { go watchPortal(ctx) })
	paintTitle(dark)
	C.themeSet(map[string]C.int{"light": 1, "dark": 2}[chosen])
}

// watchPortal asks the desktop whether it is dark, and hears of changes. Not
// every desktop answers.
func watchPortal(ctx context.Context) {
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		return
	}
	defer bus.Close()
	changes := make(chan *dbus.Signal, 16)
	bus.Signal(changes)
	bus.AddMatchSignal(dbus.WithMatchInterface(portalSettings), dbus.WithMatchMember("SettingChanged"), dbus.WithMatchArg(0, portalLook))
	soon, cancel := context.WithTimeout(ctx, 30*time.Second)
	var v dbus.Variant
	err = bus.Object("org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop").
		CallWithContext(soon, portalSettings+".Read", 0, portalLook, portalKey).Store(&v)
	cancel()
	if err == nil {
		setPortal(v)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case s, ok := <-changes:
			if !ok {
				return
			}
			if len(s.Body) == 3 && s.Body[0] == portalLook && s.Body[1] == portalKey {
				if v, ok := s.Body[2].(dbus.Variant); ok {
					setPortal(v)
				}
			}
		}
	}
}
