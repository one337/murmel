package gsignaltest

/*
#cgo pkg-config: gtk4
#include <stdint.h>
#include <stdlib.h>
#include <gtk/gtk.h>

static gboolean emit_prepare(uintptr_t source) {
	GdkContentProvider *content = NULL;
	g_signal_emit_by_name((gpointer)source, "prepare", 1.0, 1.0, &content);
	if (content == NULL)
		return FALSE;
	g_object_unref(content);
	return TRUE;
}

static guint emit_enter(uintptr_t target) {
	GdkDragAction action = 0;
	g_signal_emit_by_name((gpointer)target, "enter", 1.0, 1.0, &action);
	return action;
}

static gboolean emit_drop_string(uintptr_t target, const char *text) {
	GValue v = G_VALUE_INIT;
	g_value_init(&v, G_TYPE_STRING);
	g_value_set_string(&v, text);
	gboolean ret = FALSE;
	g_signal_emit_by_name((gpointer)target, "drop", &v, 1.0, 1.0, &ret);
	g_value_unset(&v);
	return ret;
}
*/
import "C"

import (
	"runtime"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
)

// EmitDragPrepare emits a GtkDragSource's prepare signal, as the start of a
// drag does, and reports whether there is something to drag. Main loop only.
func EmitDragPrepare(source coreglib.Objector) bool {
	o := coreglib.BaseObject(source)
	ok := C.emit_prepare(C.uintptr_t(o.Native())) != 0
	runtime.KeepAlive(o)
	return ok
}

// EmitDragEnter emits a GtkDropTarget's enter signal and reports whether
// the target would take a drop. Main loop only.
func EmitDragEnter(target coreglib.Objector) bool {
	o := coreglib.BaseObject(target)
	ok := C.emit_enter(C.uintptr_t(o.Native())) != 0
	runtime.KeepAlive(o)
	return ok
}

// EmitDropString emits a GtkDropTarget's drop signal with text and returns
// the target's answer. Main loop only.
func EmitDropString(target coreglib.Objector, text string) bool {
	o := coreglib.BaseObject(target)
	cs := C.CString(text)
	defer C.free(unsafe.Pointer(cs))
	ok := C.emit_drop_string(C.uintptr_t(o.Native()), cs) != 0
	runtime.KeepAlive(o)
	return ok
}
