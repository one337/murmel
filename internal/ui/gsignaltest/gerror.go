package gsignaltest

/*
#cgo pkg-config: gtk4
#include <gtk/gtk.h>

static GError *dialog_dismissed(void) {
	return g_error_new_literal(GTK_DIALOG_ERROR, GTK_DIALOG_ERROR_DISMISSED, "Dismissed by user");
}

static GError *dialog_failed(void) {
	return g_error_new_literal(GTK_DIALOG_ERROR, GTK_DIALOG_ERROR_FAILED, "Failed");
}
*/
import "C"

import (
	"unsafe"

	"github.com/diamondburned/gotk4/pkg/core/gerror"
)

// DialogDismissed is the error GTK's dialogs and launchers report when the
// user closes them without a choice.
func DialogDismissed() error { return gerror.Take(unsafe.Pointer(C.dialog_dismissed())) }

// DialogFailed is the error GTK's dialogs and launchers report when they
// fail.
func DialogFailed() error { return gerror.Take(unsafe.Pointer(C.dialog_failed())) }
