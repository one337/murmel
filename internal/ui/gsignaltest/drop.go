package gsignaltest

/*
#cgo pkg-config: gtk4
#include <stdint.h>
#include <stdlib.h>
#include <gtk/gtk.h>

static gboolean emit_drop_uris(uintptr_t target, char **uris, int n) {
	GSList *files = NULL;
	for (int i = n - 1; i >= 0; i--)
		files = g_slist_prepend(files, g_file_new_for_uri(uris[i]));
	GdkFileList *list = gdk_file_list_new_from_list(files);
	g_slist_free_full(files, g_object_unref);
	GValue v = G_VALUE_INIT;
	g_value_init(&v, GDK_TYPE_FILE_LIST);
	g_value_take_boxed(&v, list);
	gboolean ret = FALSE;
	g_signal_emit_by_name((gpointer)target, "drop", &v, 1.0, 1.0, &ret);
	g_value_unset(&v);
	return ret;
}

static gboolean emit_drop_value(uintptr_t target, uintptr_t value) {
	gboolean ret = FALSE;
	g_signal_emit_by_name((gpointer)target, "drop", (GValue *)value, 1.0, 1.0, &ret);
	return ret;
}
*/
import "C"

import (
	"runtime"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
)

// EmitDropFiles emits a GtkDropTarget's drop signal with a GdkFileList of
// uris, as a drop of files would, and returns the target's answer. Main
// loop only.
func EmitDropFiles(target coreglib.Objector, uris []string) bool {
	o := coreglib.BaseObject(target)
	cs := make([]*C.char, len(uris))
	for i, u := range uris {
		cs[i] = C.CString(u)
	}
	defer func() {
		for _, c := range cs {
			C.free(unsafe.Pointer(c))
		}
	}()
	var first **C.char
	if len(cs) > 0 {
		first = &cs[0]
	}
	ok := C.emit_drop_uris(C.uintptr_t(o.Native()), first, C.int(len(cs))) != 0
	runtime.KeepAlive(o)
	return ok
}

// EmitDrop emits a GtkDropTarget's drop signal with v and returns the
// target's answer. Main loop only.
func EmitDrop(target coreglib.Objector, v *coreglib.Value) bool {
	o := coreglib.BaseObject(target)
	ok := C.emit_drop_value(C.uintptr_t(o.Native()), C.uintptr_t(v.Native())) != 0
	runtime.KeepAlive(o)
	runtime.KeepAlive(v)
	return ok
}
