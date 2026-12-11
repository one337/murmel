package ui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/rendertest"
)

// TestGTKSelfHighlightsComeFromTheAccent: one's own channel and the closed
// channel it is hidden in are tinted from the system's accent colour
// (style.css --self-*): with a test accent, both rows have the accent's
// tint.
func TestGTKSelfHighlightsComeFromTheAccent(t *testing.T) {
	needGTK(t)
	display := gdk.DisplayGetDefault()
	sheet, vars := gtk.NewCSSProvider(), gtk.NewCSSProvider()
	var win *gtk.Window
	rows := map[string]*gtk.ListBoxRow{}
	onMain(func() {
		sheet.LoadFromPath("../../data/style.css")
		vars.LoadFromString(":root { --accent-bg-color: rgb(0,200,0); }")
		gtk.StyleContextAddProviderForDisplay(display, sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		gtk.StyleContextAddProviderForDisplay(display, vars, gtk.STYLE_PROVIDER_PRIORITY_USER)
		list := gtk.NewListBox()
		list.SetSelectionMode(gtk.SelectionNone)
		for _, class := range []string{"current-channel", "self-below"} {
			row := gtk.NewListBoxRow()
			row.AddCSSClass(class)
			body := gtk.NewBox(gtk.OrientationHorizontal, 0)
			body.SetSizeRequest(200, 30)
			row.SetChild(body)
			list.Append(row)
			rows[class] = row
		}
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
		for class, row := range rows {
			pix, ok := rendertest.Draw(row)
			if !ok {
				t.Errorf("the %s row draws nothing", class)
				continue
			}
			// The row alone, without the list behind it: the accent at 16 %.
			if c, _ := pix.At(5, pix.H/2); !close3(c, 0, 200, 0, 8) || c[3] < 38 || c[3] > 44 { // unpremultiplied: rounding
				t.Errorf("%s row %v, want the accent at 16 %% (alpha 41)", class, c)
			}
		}
	})
}

func close3(c [4]byte, r, g, b byte, tol int) bool {
	d := func(a, b byte) int { return max(int(a)-int(b), int(b)-int(a)) }
	return d(c[0], r) <= tol && d(c[1], g) <= tol && d(c[2], b) <= tol
}
