// Package gsignaltest lets tests ask about GObject signal handlers, which
// gotk4 does not expose.
package gsignaltest

/*
#cgo pkg-config: gobject-2.0
#include <stdint.h>
#include <glib-object.h>

static gboolean is_connected(uintptr_t obj, gulong handler) {
	return g_signal_handler_is_connected((gpointer)obj, handler);
}
*/
import "C"

import (
	"runtime"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
)

// Connected reports whether handler is still connected to obj.
func Connected(obj coreglib.Objector, handler coreglib.SignalHandle) bool {
	o := coreglib.BaseObject(obj)
	ok := C.is_connected(C.uintptr_t(o.Native()), C.gulong(handler)) != 0
	runtime.KeepAlive(o)
	return ok
}
