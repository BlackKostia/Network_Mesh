//go:build !headless

package main

/*
#cgo pkg-config: gtk+-3.0 gdk-x11-3.0
#include <gtk/gtk.h>
#include <gdk/gdkx.h>

extern void miniDone(void);

typedef struct { int mini, width, height, min_width, min_height, gap, x, y, again; } MiniArgs;

// miniMonitor is the screen whose panel was clicked, otherwise the main one.
static GdkMonitor *miniMonitor(GdkDisplay *d) {
	GdkRectangle area;
	int x, y;
	gdk_device_get_position(gdk_seat_get_pointer(gdk_display_get_default_seat(d)), NULL, &x, &y);
	GdkMonitor *m = gdk_display_get_monitor_at_point(d, x, y);
	if (m) {
		gdk_monitor_get_workarea(m, &area);
		if (x < area.x || y < area.y || x >= area.x + area.width || y >= area.y + area.height) return m;
	}
	GdkMonitor *main = gdk_display_get_primary_monitor(d);
	return main ? main : m;
}

static void miniChange(GtkWindow *w, MiniArgs *a) {
	GdkGeometry least = {.min_width = a->min_width, .min_height = a->min_height};
	GdkRectangle whole, area;
	gtk_window_deiconify(w);
	gtk_window_unmaximize(w);
	// Without a title bar nobody drags it away or maximises it.
	gtk_window_set_decorated(w, !a->mini);
	gtk_window_set_skip_taskbar_hint(w, a->mini);
	gtk_window_set_skip_pager_hint(w, a->mini);
	gtk_window_set_keep_above(w, a->mini);
	gtk_window_set_geometry_hints(w, NULL, &least, GDK_HINT_MIN_SIZE);
	GdkMonitor *m = miniMonitor(gtk_widget_get_display(GTK_WIDGET(w)));
	if (m) {
		gdk_monitor_get_geometry(m, &whole);
		gdk_monitor_get_workarea(m, &area);
		int width = MIN(a->width, area.width), height = MIN(a->height, area.height - 2 * a->gap);
		int x = area.x + (area.width - width) / 2, y = area.y + (area.height - height) / 2;
		if (a->mini) {
			x = area.x + area.width - width - a->gap;
			y = area.y + area.height - height - a->gap;
			if (area.x > whole.x && area.x + area.width == whole.x + whole.width) x = area.x + a->gap; // the panel is on the left
			if (area.y > whole.y && area.y + area.height == whole.y + whole.height) y = area.y + a->gap; // at the top
		}
		gtk_window_resize(w, width, height);
		if (a->mini) a->height = height;
		a->x = MAX(x, area.x);
		a->y = MAX(y, area.y);
		gtk_window_move(w, a->x, a->y);
	}
}

static void miniPresent(GtkWindow *w) {
	// With the time of now the window gets the keyboard.
	GdkWindow *g = gtk_widget_get_window(GTK_WIDGET(w));
	gtk_window_present_with_time(w, g && GDK_IS_X11_WINDOW(g) ? gdk_x11_get_server_time(g) : GDK_CURRENT_TIME);
}

// miniWindow is the only window of the program. The others are menus and dialogs.
static GtkWindow *miniWindow(void) {
	GtkWindow *found = NULL;
	GList *all = gtk_window_list_toplevels();
	for (GList *l = all; l && !found; l = l->next) {
		GtkWindow *w = GTK_WINDOW(l->data);
		if (gtk_window_get_window_type(w) == GTK_WINDOW_TOPLEVEL && !GTK_IS_DIALOG(w) && gtk_bin_get_child(GTK_BIN(w))) found = w;
	}
	g_list_free(all);
	return found;
}

static gboolean miniEnd(MiniArgs *a) {
	g_free(a);
	miniDone();
	return G_SOURCE_REMOVE;
}

static gboolean miniFull(gpointer data) {
	MiniArgs *a = data;
	GtkWindow *w = miniWindow();
	if (w) {
		miniChange(w, a);
		gtk_widget_set_opacity(GTK_WIDGET(w), 1);
	}
	return miniEnd(a);
}

// miniAgain does the same for a window that was hidden, once it is shown.
static gboolean miniAgain(gpointer data) {
	MiniArgs *a = data;
	GtkWindow *w = miniWindow();
	if (w && gtk_window_get_decorated(w)) { // not the small one again
		if (!gtk_window_is_maximized(w)) miniChange(w, a);
		gtk_widget_set_opacity(GTK_WIDGET(w), 1);
	}
	g_free(a);
	return G_SOURCE_REMOVE;
}

static void miniMapped(GtkWidget *w, gpointer data) {
	g_signal_handlers_disconnect_by_func(w, miniMapped, data);
	g_timeout_add(150, miniAgain, data);
}

// miniSettle moves the shown window if the desktop has put it elsewhere, and
// lets it be seen only then.
static gboolean miniSettle(gpointer data) {
	MiniArgs *a = data;
	GtkWindow *w = miniWindow();
	GdkWindow *g = w ? gtk_widget_get_window(GTK_WIDGET(w)) : NULL;
	int x, y, width, height;
	if (g) {
		// Some desktops take the shadow away from the size, though it is gone.
		gtk_window_get_size(w, &width, &height);
		if (height < a->height && a->again-- > 0) {
			gtk_window_resize(w, a->width, a->height);
			gdk_window_move(g, a->x, a->y);
			return G_SOURCE_CONTINUE;
		}
		gdk_window_get_root_origin(g, &x, &y);
		if ((x != a->x || y != a->y) && a->again-- > 0) {
			gdk_window_move(g, a->x, a->y);
			return G_SOURCE_CONTINUE;
		}
		gtk_widget_set_opacity(GTK_WIDGET(w), 1);
		if (!gtk_window_is_active(w)) miniPresent(w); // some desktops give the keyboard only on a second request
	}
	return miniEnd(a);
}

static gboolean miniOpen(gpointer data) {
	MiniArgs *a = data;
	GtkWindow *w = miniWindow();
	if (!w) return miniEnd(a);
	gtk_widget_realize(GTK_WIDGET(w));
	miniChange(w, a);
	// GTK forgets the place of a window that it has not shown yet, and the
	// desktop would show it in the middle or in the corner first.
	gdk_window_move_resize(gtk_widget_get_window(GTK_WIDGET(w)), a->x, a->y, a->width, a->height);
	miniPresent(w);
	g_timeout_add(40, miniSettle, a);
	return G_SOURCE_REMOVE;
}

static gboolean miniApply(gpointer data) {
	MiniArgs *a = data;
	GtkWindow *w = miniWindow();
	if (!w) return miniEnd(a);
	if (!a->mini) {
		if (gtk_window_get_titlebar(w) && gtk_widget_get_mapped(GTK_WIDGET(w))) {
			// When the shadow comes back, some desktops make the window larger
			// by it. So the size comes after that, and nobody sees it change.
			gtk_widget_set_opacity(GTK_WIDGET(w), 0);
			gtk_window_set_decorated(w, TRUE);
			g_timeout_add(150, miniFull, a);
			return G_SOURCE_REMOVE;
		}
		miniChange(w, a);
		if (gtk_window_get_titlebar(w)) {
			gtk_widget_set_opacity(GTK_WIDGET(w), 0);
			g_signal_connect(w, "map", G_CALLBACK(miniMapped), g_memdup2(a, sizeof(*a)));
		}
		return miniEnd(a);
	}
	a->again = 5;
	gtk_widget_set_opacity(GTK_WIDGET(w), 0);
	if (!gtk_widget_get_visible(GTK_WIDGET(w))) return miniOpen(a);
	// The desktop needs a moment to forget that the window was maximised.
	gtk_widget_hide(GTK_WIDGET(w));
	g_timeout_add(100, miniOpen, a);
	return G_SOURCE_REMOVE;
}

static void miniStart(MiniArgs a) { g_idle_add(miniApply, g_memdup2(&a, sizeof(a))); }
*/
import "C"

import (
	"context"
	"time"
)

var miniApplied = make(chan struct{}, 8)

//export miniDone
func miniDone() {
	select {
	case miniApplied <- struct{}{}:
	default:
	}
}

// openMini shows the small window at the corner of the panel, without a title
// bar. Wails would show it at the old place first, and does not know where the
// panel is.
func openMini(context.Context) bool {
	return changeMini(C.MiniArgs{1, miniWidth, miniHeight, miniWidth, miniHeight - 200, miniEdge, 0, 0, 0})
}

// closeMini makes the window the usual one, in the middle.
func closeMini(_ context.Context, size windowSize) bool {
	return changeMini(C.MiniArgs{0, C.int(size.Width), C.int(size.Height), minWidth, minHeight, 0, 0, 0, 0})
}

func changeMini(a C.MiniArgs) bool {
	C.miniStart(a)
	select {
	case <-miniApplied:
	case <-time.After(time.Second): // the window is closing
	}
	return true
}
