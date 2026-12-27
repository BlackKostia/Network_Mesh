//go:build !headless

package main

/*
#cgo pkg-config: gtk+-3.0 gdk-x11-3.0
#include <stdlib.h>
#include <gtk/gtk.h>
#include <gdk/gdkx.h>

typedef struct { GBytes *png; char *file; } Icon;

static void iconFree(gpointer data) {
	Icon *icon = data;
	g_bytes_unref(icon->png);
	g_free(icon->file);
	g_free(icon);
}

// iconApply gives the window its icon in every usual size. Some desktops show
// the only one of 256 pixels cut or not at all when they switch windows.
static gboolean iconApply(gpointer data) {
	Icon *icon = data;
	GInputStream *in = g_memory_input_stream_new_from_bytes(icon->png);
	GdkPixbuf *whole = gdk_pixbuf_new_from_stream(in, NULL, NULL);
	g_object_unref(in);
	if (!whole) return G_SOURCE_REMOVE;
	const int sizes[] = {16, 22, 24, 32, 48, 64, 96, 128, 256};
	GList *all = NULL;
	for (guint i = 0; i < G_N_ELEMENTS(sizes); i++) {
		GdkPixbuf *p = gdk_pixbuf_scale_simple(whole, sizes[i], sizes[i], GDK_INTERP_BILINEAR);
		if (p) all = g_list_append(all, p);
	}
	gtk_window_set_default_icon_list(all); // for the dialogs
	GList *windows = gtk_window_list_toplevels();
	for (GList *l = windows; l; l = l->next) {
		gtk_window_set_icon_list(GTK_WINDOW(l->data), all);
		// Cinnamon looks for the icon of the menu entry in the icon theme, and
		// shows the sign of a missing picture if that fails. With this it takes
		// the file.
		GdkWindow *g = gtk_widget_get_window(GTK_WIDGET(l->data));
		if (*icon->file && g && GDK_IS_X11_WINDOW(g)) gdk_x11_window_set_utf8_property(g, "_NET_WM_XAPP_ICON_NAME", icon->file);
	}
	g_list_free(windows);
	g_list_free_full(all, g_object_unref);
	g_object_unref(whole);
	return G_SOURCE_REMOVE;
}

static void iconStart(const void *png, gsize size, const char *file) {
	Icon *icon = g_new(Icon, 1);
	icon->png = g_bytes_new(png, size);
	icon->file = g_strdup(file);
	g_idle_add_full(G_PRIORITY_DEFAULT_IDLE, iconApply, icon, iconFree);
}
*/
import "C"

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"network-mesh/internal/autostart"
)

const iconFile = "hicolor/256x256/apps/network-mesh.png"

// nameWindows makes the desktop find our menu entry, and with it the icon, for
// the windows. GTK would take the name of the file, which a downloaded or an
// old copy has another one of, and Wails sets the name too late for this.
func nameWindows() {
	name := C.CString("network-mesh")
	defer C.free(unsafe.Pointer(name))
	C.g_set_prgname(name)
}

// setWindowIcons needs the icon that integrate has put in its place.
func setWindowIcons(t autostart.Target) {
	file := "/usr/share/icons/" + iconFile
	if !strings.HasPrefix(t.Exe, "/usr/") {
		data, _ := dataHome()
		file = filepath.Join(data, "icons", iconFile)
	}
	if b, err := os.ReadFile(file); err != nil || !bytes.Equal(b, appIcon) {
		file = ""
	}
	name := C.CString(file)
	defer C.free(unsafe.Pointer(name))
	C.iconStart(unsafe.Pointer(&appIcon[0]), C.gsize(len(appIcon)), name)
}
