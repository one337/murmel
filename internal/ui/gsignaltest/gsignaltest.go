// Package gsignaltest lets tests ask about GObject signal handlers, which
// gotk4 does not expose.
package gsignaltest

/*
#cgo pkg-config: gobject-2.0
#include <stdint.h>
#include <stdlib.h>
#include <glib-object.h>

static gboolean is_connected(uintptr_t obj, gulong handler) {
	return g_signal_handler_is_connected((gpointer)obj, handler);
}

static gboolean emit_string_bool(uintptr_t obj, const char *signal, const char *arg) {
	gboolean ret = FALSE;
	g_signal_emit_by_name((gpointer)obj, signal, arg, &ret);
	return ret;
}
static gboolean emit_key_pressed(uintptr_t obj, guint keyval, guint keycode, guint state) {
	gboolean ret = FALSE;
	g_signal_emit_by_name((gpointer)obj, "key-pressed", keyval, keycode, state, &ret);
	return ret;
}
*/
import "C"

import (
	"runtime"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
)

// Connected reports whether handler is still connected to obj.
func Connected(obj coreglib.Objector, handler coreglib.SignalHandle) bool {
	o := coreglib.BaseObject(obj)
	ok := C.is_connected(C.uintptr_t(o.Native()), C.gulong(handler)) != 0
	runtime.KeepAlive(o)
	return ok
}

// EmitStringBool emits signal with one string argument on obj and returns
// the handlers' boolean answer (gotk4's Emit loses it, e.g. for a
// GtkLabel's activate-link). Main loop only.
func EmitStringBool(obj coreglib.Objector, signal, arg string) bool {
	o := coreglib.BaseObject(obj)
	cs, ca := C.CString(signal), C.CString(arg)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(ca))
	ok := C.emit_string_bool(C.uintptr_t(o.Native()), cs, ca) != 0
	runtime.KeepAlive(o)
	return ok
}

// EmitKeyPressed emits key-pressed on the key controller obj and returns
// whether a handler took the key (gotk4's Emit fails on the answer).
// Main loop only.
func EmitKeyPressed(obj coreglib.Objector, keyval, keycode, state uint) bool {
	o := coreglib.BaseObject(obj)
	ok := C.emit_key_pressed(C.uintptr_t(o.Native()), C.guint(keyval), C.guint(keycode), C.guint(state)) != 0
	runtime.KeepAlive(o)
	return ok
}
