package identities

import (
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/i18n"
)

// shownAlert is the alert dialog win shows (nil: none).
func shownAlert(win *adw.Window) *adw.AlertDialog {
	d := win.VisibleDialog()
	if d == nil {
		return nil
	}
	a, _ := coreglib.BaseObject(d).Cast().(*adw.AlertDialog)
	return a
}

// buttonLabelled returns the button below w with the label text.
func buttonLabelled(w gtk.Widgetter, text string) *gtk.Button {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if b, ok := c.(*gtk.Button); ok && b.Label() == text {
			return b
		}
		if b := buttonLabelled(c, text); b != nil {
			return b
		}
	}
	return nil
}

// When the backup offered after creating a certificate fails, the dialog
// that says so has OK as the answer of both Enter and Escape.
func TestGTKBackupFailedResponses(t *testing.T) {
	needGTK(t)
	m := testManager(t)
	var win *adw.Window
	onMain(func() {
		win = adw.NewWindow()
		win.Present()
		// An identity that cannot be loaded makes the backup fail.
		offerBackup(win, m, certs.IdentityMeta{ID: "sha256:gone", Name: "Gone"})
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	var backUp *gtk.Button
	waitMain(t, "the offer to back up", func() bool {
		if a := shownAlert(win); a != nil && a.Heading() == i18n.Tr("Certificate Created") {
			backUp = buttonLabelled(a, i18n.Tr("_Back Up…"))
		}
		return backUp != nil
	})
	onMain(func() { backUp.Emit("clicked") })
	waitMain(t, "the dialog saying the backup failed", func() bool {
		a := shownAlert(win)
		return a != nil && a.Heading() == i18n.Tr("Backup Failed")
	})
	onMain(func() {
		a := shownAlert(win)
		if a.DefaultResponse() != "ok" || a.CloseResponse() != "ok" {
			t.Errorf("default %q, close %q; want ok for both", a.DefaultResponse(), a.CloseResponse())
		}
		a.ForceClose()
	})
}
