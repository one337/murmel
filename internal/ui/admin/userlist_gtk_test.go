package admin

import (
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
)

// The list of registered users has just the button to close that windows
// have, where the desktop puts it.
func TestGTKUserListCloses(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		layout string
		right  bool
	}{{"appmenu:close", true}, {"close:", false}} {
		var win *adw.Window
		var d *adw.Dialog
		closed := false
		onMain(func() {
			s := coreglib.BaseObject(gtk.SettingsGetDefault())
			before := s.ObjectProperty("gtk-decoration-layout")
			s.SetObjectProperty("gtk-decoration-layout", tt.layout)
			t.Cleanup(func() { onMain(func() { s.SetObjectProperty("gtk-decoration-layout", before) }) })
			win = adw.NewWindow()
			win.SetDefaultSize(700, 600)
			win.Present()
			t.Cleanup(func() { onMain(func() { win.Destroy() }) })
			ShowUserList(win, bus.New(nil))
			d = win.VisibleDialog()
			d.ConnectClosed(func() { closed = true })
		})
		waitFor(t, tt.layout+": one button", func() bool {
			b := headerButtons(d)
			if len(b) != 1 || !b[0].HasCSSClass("close") || b[0].Width() == 0 {
				return false
			}
			bounds, ok := b[0].ComputeBounds(d.Child())
			return ok && (bounds.X() > float32(gtk.BaseWidget(d.Child()).Width())/2) == tt.right
		})
		onMain(func() { headerButtons(d)[0].Activate() })
		waitFor(t, tt.layout+": closed", func() bool { return closed })
	}
}
