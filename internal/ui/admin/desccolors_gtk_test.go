package admin

import (
	"fmt"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/rendertest"
)

// The editor of a description and its preview draw text in any colour with a contrast of
// at least 4.5:1, in the light and in the dark style.
func TestGTKPreviewColorsAreReadable(t *testing.T) {
	needGTK(t)
	colors := []string{"#ffff00", "#ff0000", "#0000ff", "#000000", "#ffffff", "#808080"}
	html := ""
	for _, c := range colors {
		html += `<p><span style="color:` + c + `">HHHHH</span></p>`
	}
	sm, display := adw.StyleManagerGetDefault(), gdk.DisplayGetDefault()
	var e *descEditor
	var win *adw.Window
	var dialog *adw.Dialog
	onMain(func() {
		sheet, big := gtk.NewCSSProvider(), gtk.NewCSSProvider()
		sheet.LoadFromPath("../../../data/style.css")
		big.LoadFromString(`viewport label, textview { font-size: 32px; font-weight: 900; }`)
		gtk.StyleContextAddProviderForDisplay(display, sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		gtk.StyleContextAddProviderForDisplay(display, big, gtk.STYLE_PROVIDER_PRIORITY_USER)
		e = newDescEditor(html, 0)
		dialog = adw.NewDialog()
		dialog.SetContentWidth(700)
		dialog.SetContentHeight(500)
		dialog.SetChild(e.root)
		win = adw.NewWindow()
		win.SetDefaultSize(1000, 700)
		win.SetContent(gtk.NewLabel(""))
		win.Present()
		dialog.Present(win)
		t.Cleanup(func() {
			onMain(func() {
				win.Destroy()
				gtk.StyleContextRemoveProviderForDisplay(display, sheet)
				gtk.StyleContextRemoveProviderForDisplay(display, big)
				sm.SetColorScheme(adw.ColorSchemeDefault)
			})
		})
	})
	label := func() *gtk.Label {
		if box, ok := e.preview.FirstChild().(*gtk.Box); ok {
			l, _ := box.FirstChild().(*gtk.Label)
			return l
		}
		return nil
	}
	for _, s := range []struct {
		name   string
		scheme adw.ColorScheme
		dark   bool
	}{{"light", adw.ColorSchemeForceLight, false}, {"dark", adw.ColorSchemeForceDark, true}} {
		last := ""
		t.Cleanup(func() {
			if t.Failed() {
				t.Log(s.name, last)
			}
		})
		onMain(func() { sm.SetColorScheme(s.scheme) })
		waitFor(t, "the colours in the "+s.name+" style", func() bool {
			l := label()
			if sm.Dark() != s.dark || l == nil || !l.IsDrawable() || l.Height() < 100 {
				return false
			}
			all := win.FirstChild() // with the dialog's own background
			p, ok := rendertest.Draw(all)
			r, in := l.ComputeBounds(all)
			if !ok || !in {
				return false
			}
			for i := range colors {
				line := l.Height() / len(colors)
				ratio, text, on := p.Contrast(int(r.X()-p.X0), int(r.Y()-p.Y0)+i*line, l.Width(), line)
				last = fmt.Sprintf("%s is drawn as %v on %v, %.2f:1", colors[i], text, on, ratio)
				if ratio < 4.5 || on[3] != 255 {
					return false
				}
				x, y, w, h := rendertest.TextLine(e.ed.View(), i, all)
				ratio, text, on = p.Contrast(x-int(p.X0), y-int(p.Y0), w, h)
				last = fmt.Sprintf("in the editor %s is drawn as %v on %v, %.2f:1", colors[i], text, on, ratio)
				if ratio < 4.5 || on[3] != 255 {
					return false
				}
			}
			return true
		})
	}
}
