// Package a11ytest lets tests check what screen readers get from a widget
// (its accessible name), which gotk4 cannot read back.
package a11ytest

/*
#cgo pkg-config: gtk4
#include <stdint.h>
#include <stdlib.h>
#include <gtk/gtk.h>

static char *check_label(uintptr_t acc, const char *want) {
	return gtk_test_accessible_check_property(GTK_ACCESSIBLE((gpointer)acc), GTK_ACCESSIBLE_PROPERTY_LABEL, want);
}
*/
import "C"

import (
	"runtime"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
)

// LabelIs reports whether the accessible name (label property) of acc is
// want; otherwise GTK's description of what it is instead. Main loop only.
func LabelIs(acc coreglib.Objector, want string) (bool, string) {
	o := coreglib.BaseObject(acc)
	cw := C.CString(want)
	defer C.free(unsafe.Pointer(cw))
	msg := C.check_label(C.uintptr_t(o.Native()), cw)
	runtime.KeepAlive(o)
	if msg == nil {
		return true, ""
	}
	defer C.free(unsafe.Pointer(msg))
	return false, C.GoString(msg)
}
