//go:build !headless

package main

/*
#cgo pkg-config: gtk+-3.0
#include <stdlib.h>
#include <gtk/gtk.h>

static int cornersOn = 0;
static GtkCssProvider *cornersStyle = NULL;
static char *cornersFirst = NULL; // the CSS of the first moment, or GTK counts with a title bar of another height

// What lies under the corners of the page: the shadow of the window.
static cairo_surface_t *cornersUnder[4];

// cornersPlace is the left upper end of a corner: 0 and 1 are at the bottom, 2
// and 3 at the top. Those belong to the title bar, if it is there.
static gboolean cornersPlace(GtkWidget *page, int i, int r, int *x, int *y) {
	GtkWidget *w = gtk_widget_get_toplevel(page);
	GdkWindow *g = gtk_widget_get_window(w);
	if (!g || gdk_window_get_state(g) & (GDK_WINDOW_STATE_MAXIMIZED | GDK_WINDOW_STATE_FULLSCREEN | GDK_WINDOW_STATE_TILED)) return FALSE;
	*x = i % 2 ? gtk_widget_get_allocated_width(page) - r : 0;
	*y = i < 2 ? gtk_widget_get_allocated_height(page) - r : 0;
	return i < 2 || !gtk_window_get_decorated(GTK_WINDOW(w));
}

static gboolean cornersKeep(GtkWidget *page, cairo_t *c, gpointer radius) {
	int r = GPOINTER_TO_INT(radius), x, y;
	for (int i = 0; i < 4; i++) {
		g_clear_pointer(&cornersUnder[i], cairo_surface_destroy);
		if (!cornersPlace(page, i, r, &x, &y)) continue;
		double dx = x, dy = y;
		cairo_user_to_device(c, &dx, &dy);
		cornersUnder[i] = cairo_surface_create_similar(cairo_get_target(c), CAIRO_CONTENT_COLOR_ALPHA, r, r);
		cairo_t *to = cairo_create(cornersUnder[i]);
		cairo_set_source_surface(to, cairo_get_target(c), -dx, -dy);
		cairo_set_operator(to, CAIRO_OPERATOR_SOURCE);
		cairo_paint(to);
		cairo_destroy(to);
	}
	return FALSE;
}

// cornersCut brings it back over the page, outside the curve.
static gboolean cornersCut(GtkWidget *page, cairo_t *c, gpointer radius) {
	int r = GPOINTER_TO_INT(radius), x, y;
	for (int i = 0; i < 4; i++) {
		if (!cornersUnder[i] || !cornersPlace(page, i, r, &x, &y)) continue;
		cairo_save(c);
		cairo_rectangle(c, x, y, r, r);
		cairo_clip(c);
		cairo_rectangle(c, x, y, r, r);
		cairo_new_sub_path(c);
		cairo_arc(c, i % 2 ? x : x + r, i < 2 ? y : y + r, r, 0, 2 * G_PI);
		cairo_set_fill_rule(c, CAIRO_FILL_RULE_EVEN_ODD);
		cairo_clip(c);
		cairo_set_operator(c, CAIRO_OPERATOR_SOURCE);
		cairo_set_source_surface(c, cornersUnder[i], x, y);
		cairo_paint(c);
		cairo_restore(c);
	}
	return FALSE;
}

// cornersAdd sees the window before it is shown for the first time. Later it
// could not get another title bar.
static gboolean cornersAdd(GSignalInvocationHint *hint, guint n, const GValue *args, gpointer radius) {
	GtkWidget *w = g_value_get_object(args);
	if (!GTK_IS_WINDOW(w) || GTK_IS_DIALOG(w) || gtk_window_get_window_type(GTK_WINDOW(w)) != GTK_WINDOW_TOPLEVEL) return TRUE;
	GdkScreen *s = gtk_widget_get_screen(w);
	if (gtk_widget_get_realized(w) || !gdk_screen_is_composited(s) || !gdk_screen_get_rgba_visual(s)) return FALSE; // the corners would be black
	gtk_widget_set_name(w, "network-mesh");
	GtkWidget *bar = gtk_header_bar_new();
	gtk_widget_set_name(bar, "network-mesh-title");
	gtk_header_bar_set_title(GTK_HEADER_BAR(bar), "Network_Mesh");
	gtk_header_bar_set_has_subtitle(GTK_HEADER_BAR(bar), FALSE);
	gtk_header_bar_set_show_close_button(GTK_HEADER_BAR(bar), TRUE);
	gtk_widget_show(bar);
	gtk_window_set_titlebar(GTK_WINDOW(w), bar);
	cornersStyle = gtk_css_provider_new();
	gtk_css_provider_load_from_data(cornersStyle, cornersFirst, -1, NULL);
	gtk_style_context_add_provider_for_screen(s, GTK_STYLE_PROVIDER(cornersStyle), GTK_STYLE_PROVIDER_PRIORITY_APPLICATION);
	g_signal_connect(g_value_get_object(args + 1), "draw", G_CALLBACK(cornersKeep), radius);
	g_signal_connect_after(g_value_get_object(args + 1), "draw", G_CALLBACK(cornersCut), radius);
	g_atomic_int_set(&cornersOn, 1);
	return FALSE;
}

static void cornersSet(int radius, char *css) {
	cornersFirst = css;
	g_type_class_ref(GTK_TYPE_CONTAINER);
	g_signal_add_emission_hook(g_signal_lookup("add", GTK_TYPE_CONTAINER), 0, cornersAdd, GINT_TO_POINTER(radius), NULL);
}

static gboolean cornersCSS(gpointer css) {
	if (cornersStyle) gtk_css_provider_load_from_data(cornersStyle, css, -1, NULL);
	g_free(css);
	return G_SOURCE_REMOVE;
}
static void cornersPaint(char *css) { g_idle_add(cornersCSS, g_strdup(css)); }
static int cornersRound(void) { return g_atomic_int_get(&cornersOn); }
*/
import "C"

import (
	"strings"
	"unsafe"
)

// cornerRadius is also in ui/style.css, for the frame of the small window.
const cornerRadius = 10

// titleCSS has the colors of the page, see ui/style.css. Nothing else of GTK changes.
const titleCSS = `
#network-mesh-title { min-height: 36px; padding: 0 6px; background: SUNK; color: INK; border: 0; border-bottom: 1px solid LINE; box-shadow: none; }
#network-mesh-title:backdrop { color: DIM; }
#network-mesh-title .title { font-weight: 600; }
#network-mesh-title button { color: inherit; background: none; border-color: transparent; box-shadow: none; text-shadow: none; -gtk-icon-shadow: none; }
#network-mesh-title button:hover { background: LINE; }
#network-mesh { background: none; }
#network-mesh > decoration { border-radius: 10px; }
#network-mesh > #network-mesh-title { border-radius: 10px 10px 0 0; }
#network-mesh.maximized > decoration, #network-mesh.fullscreen > decoration, #network-mesh.tiled > decoration,
#network-mesh.maximized > #network-mesh-title, #network-mesh.fullscreen > #network-mesh-title, #network-mesh.tiled > #network-mesh-title { border-radius: 0; }
`

// roundCorners gives the window a title bar of its own with round corners. The
// frames of most Linux desktops are square at the bottom, and the program
// cannot change them. It has to run before the window is made. The desktops of
// Windows 11 and macOS do it by themselves.
func roundCorners(dark bool) { C.cornersSet(cornerRadius, C.CString(titleStyle(dark))) }

// ownCorners says whether the program has rounded them.
func ownCorners() bool { return C.cornersRound() != 0 }

func titleStyle(dark bool) string {
	colors := strings.NewReplacer("SUNK", "#ebeeea", "INK", "#1b211d", "LINE", "#dcdfd9", "DIM", "#5d6760")
	if dark {
		colors = strings.NewReplacer("SUNK", "#272e2a", "INK", "#e8ece9", "LINE", "#353e39", "DIM", "#a0aba4")
	}
	return colors.Replace(titleCSS)
}

func paintTitle(dark bool) {
	css := C.CString(titleStyle(dark))
	C.cornersPaint(css)
	C.free(unsafe.Pointer(css))
}
