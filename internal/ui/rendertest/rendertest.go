// Package rendertest lets tests look at the pixels a widget draws, which
// gotk4 cannot reach (its wrapper for render nodes treats them as GObjects).
package rendertest

/*
#cgo pkg-config: gtk4
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <gtk/gtk.h>

// draw renders the widget as it is shown now into RGBA pixels (malloced,
// stride w*4); NULL if it draws nothing.
static guchar *draw(uintptr_t widget, int *w, int *h) {
	GtkWidget *wid = GTK_WIDGET((gpointer)widget);
	*w = gtk_widget_get_width(wid);
	*h = gtk_widget_get_height(wid);
	if (*w <= 0 || *h <= 0) return NULL;
	GtkNative *native = gtk_widget_get_native(wid);
	if (native == NULL) return NULL;
	GtkWidget *parent = gtk_widget_get_parent(wid);
	if (parent == NULL) return NULL;
	// Drawn afresh, as its parent would; then moved back to the widget's
	// own origin.
	graphene_point_t origin;
	if (!gtk_widget_compute_point(wid, parent, &GRAPHENE_POINT_INIT(0, 0), &origin)) return NULL;
	GtkSnapshot *snap = gtk_snapshot_new();
	gtk_snapshot_translate(snap, &GRAPHENE_POINT_INIT(-origin.x, -origin.y));
	gtk_widget_snapshot_child(parent, wid, snap);
	GskRenderNode *node = gtk_snapshot_free_to_node(snap);
	if (node == NULL) return NULL;
	GdkTexture *tex = gsk_renderer_render_texture(gtk_native_get_renderer(native), node, NULL);
	gsk_render_node_unref(node);
	*w = gdk_texture_get_width(tex);
	*h = gdk_texture_get_height(tex);
	GdkTextureDownloader *dl = gdk_texture_downloader_new(tex);
	gdk_texture_downloader_set_format(dl, GDK_MEMORY_R8G8B8A8);
	guchar *pix = malloc((size_t)*w * *h * 4);
	gdk_texture_downloader_download_into(dl, pix, (gsize)*w * 4);
	gdk_texture_downloader_free(dl);
	g_object_unref(tex);
	return pix;
}
*/
import "C"

import (
	"runtime"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Pixels are a widget's drawing: RGBA, 4 bytes per pixel, row by row.
type Pixels struct {
	W, H int
	RGBA []byte
}

// At returns the pixel at x, y (ok false outside).
func (p Pixels) At(x, y int) (c [4]byte, ok bool) {
	if x < 0 || y < 0 || x >= p.W || y >= p.H {
		return c, false
	}
	copy(c[:], p.RGBA[(y*p.W+x)*4:])
	return c, true
}

// Draw renders w as it is shown now (main loop only); ok false if it
// draws nothing.
func Draw(w gtk.Widgetter) (Pixels, bool) {
	o := coreglib.BaseObject(w)
	var cw, ch C.int
	pix := C.draw(C.uintptr_t(o.Native()), &cw, &ch)
	runtime.KeepAlive(o)
	if pix == nil {
		return Pixels{}, false
	}
	defer C.free(unsafe.Pointer(pix))
	n := int(cw) * int(ch) * 4
	return Pixels{W: int(cw), H: int(ch), RGBA: C.GoBytes(unsafe.Pointer(pix), C.int(n))}, true
}
