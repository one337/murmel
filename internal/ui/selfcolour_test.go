package ui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/rendertest"
)

// TestGTKSelfHighlightsComeFromTheAccent: one's own channel and the ring
// around one's own avatar are coloured from the system's accent colour
// (style.css --self-*): with a test accent, the channel row has the
// accent's tint and the ring the accent itself.
func TestGTKSelfHighlightsComeFromTheAccent(t *testing.T) {
	needGTK(t)
	display := gdk.DisplayGetDefault()
	sheet, vars := gtk.NewCSSProvider(), gtk.NewCSSProvider()
	var win *gtk.Window
	var row *gtk.ListBoxRow
	var ring *gtk.Box
	onMain(func() {
		sheet.LoadFromPath("../../data/style.css")
		vars.LoadFromString(":root { --accent-bg-color: rgb(0,200,0); }")
		gtk.StyleContextAddProviderForDisplay(display, sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		gtk.StyleContextAddProviderForDisplay(display, vars, gtk.STYLE_PROVIDER_PRIORITY_USER)
		list := gtk.NewListBox()
		list.SetSelectionMode(gtk.SelectionNone)
		row = gtk.NewListBoxRow()
		row.AddCSSClass("current-channel")
		body := gtk.NewBox(gtk.OrientationHorizontal, 0)
		body.SetSizeRequest(200, 30)
		ring = gtk.NewBox(gtk.OrientationHorizontal, 0)
		ring.AddCSSClass("overview-avatar")
		ring.AddCSSClass("own")
		ring.SetSizeRequest(20, 20)
		ring.SetHAlign(gtk.AlignEnd)
		ring.SetVAlign(gtk.AlignCenter)
		body.Append(gtk.NewBox(gtk.OrientationHorizontal, 0))
		gtk.BaseWidget(body.FirstChild()).SetHExpand(true)
		body.Append(ring)
		row.SetChild(body)
		list.Append(row)
		win = gtk.NewWindow()
		win.SetChild(list)
		win.Present()
	})
	t.Cleanup(func() {
		onMain(func() {
			win.Destroy()
			gtk.StyleContextRemoveProviderForDisplay(display, vars)
			gtk.StyleContextRemoveProviderForDisplay(display, sheet)
		})
	})
	time.Sleep(300 * time.Millisecond)
	onMain(func() {
		pix, ok := rendertest.Draw(row)
		if !ok {
			t.Error("the row draws nothing")
			return
		}
		// The row alone, without the list behind it: the accent at 16 %.
		if c, _ := pix.At(5, pix.H/2); !close3(c, 0, 200, 0, 8) || c[3] < 38 || c[3] > 44 { // unpremultiplied: rounding
			t.Errorf("own channel row %v, want the accent at 16 %% (alpha 41)", c)
		}
		rp, ok := rendertest.Draw(ring)
		if !ok {
			t.Error("the ring draws nothing")
			return
		}
		if c, _ := rp.At(rp.W/2, rp.H/2); !close3(c, 0, 200, 0, 3) {
			t.Errorf("own avatar ring %v, want the accent colour", c)
		}
	})
}

func close3(c [4]byte, r, g, b byte, tol int) bool {
	d := func(a, b byte) int { return max(int(a)-int(b), int(b)-int(a)) }
	return d(c[0], r) <= tol && d(c[1], g) <= tol && d(c[2], b) <= tol
}
