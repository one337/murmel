package admin

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/rendertest"
)

// linkPixels counts the pixels of the editor's text drawn in colour c:
// glyph pixels are c blended with the background (anti-aliasing), so a
// pixel counts when it lies at least halfway from the background to c,
// the same way in every channel.
func linkPixels(e *descEditor, c *gdk.RGBA) int {
	pix, ok := rendertest.Draw(e.view)
	if !ok || c == nil {
		return 0
	}
	bg, _ := pix.At(1, 1)
	// Libadwaita's colours can lie slightly outside sRGB; drawn, they are
	// clamped.
	ch := func(v float32) float64 { return min(255, max(0, float64(v)*255)) }
	want := [3]float64{ch(c.Red()), ch(c.Green()), ch(c.Blue())}
	n := 0
	for y := 0; y < pix.H; y++ {
		for x := 0; x < pix.W; x++ {
			p, _ := pix.At(x, y)
			lo, hi, used := 2.0, -1.0, 0
			for i := range 3 {
				span := want[i] - float64(bg[i])
				if span > -30 && span < 30 {
					if d := float64(p[i]) - float64(bg[i]); d > 30 || d < -30 {
						lo = -1 // moves where c does not
					}
					continue
				}
				a := (float64(p[i]) - float64(bg[i])) / span
				lo, hi, used = min(lo, a), max(hi, a), used+1
			}
			if used > 0 && lo >= 0.5 && hi-lo < 0.12 {
				n++
			}
		}
	}
	return n
}

// TestGTKDescriptionLinksInTheLinkColour: link marks in the description
// editor are drawn in the style's link colour, also after a switch to the
// dark style (text tags do not follow the style by themselves).
func TestGTKDescriptionLinksInTheLinkColour(t *testing.T) {
	needGTK(t)
	display := gdk.DisplayGetDefault()
	sheet := gtk.NewCSSProvider()
	sm := adw.StyleManagerGetDefault()
	var e *descEditor
	var win *gtk.Window
	onMain(func() {
		sheet.LoadFromPath("../../../data/style.css")
		gtk.StyleContextAddProviderForDisplay(display, sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		sm.SetColorScheme(adw.ColorSchemeForceLight)
		e = newDescEditor(`<p>Rules: <a href="https://example.org/rules">a site with a long link text that runs on and on, so that enough of its glyphs are drawn</a></p>`, 0)
		win = gtk.NewWindow()
		win.SetDefaultSize(700, 500)
		win.SetChild(e.root)
		win.Present()
	})
	t.Cleanup(func() {
		onMain(func() {
			win.Destroy()
			gtk.StyleContextRemoveProviderForDisplay(display, sheet)
			sm.SetColorScheme(adw.ColorSchemeDefault)
		})
	})
	var light *gdk.RGBA
	waitFor(t, "the link in the link colour (light)", func() bool {
		light = e.linkSwatch.Color()
		return e.view.Mapped() && linkPixels(e, light) > 20
	})
	onMain(func() { sm.SetColorScheme(adw.ColorSchemeForceDark) })
	time.Sleep(200 * time.Millisecond)
	waitFor(t, "the link in the dark style's link colour", func() bool {
		dark := e.linkSwatch.Color()
		return dark != nil && dark.String() != light.String() && linkPixels(e, dark) > 20
	})

	// A link set while the editor is shown (toolbar: Link, address, Apply)
	// has the link colour too.
	onMain(func() {
		e.buffer.SetText("")
		e.buffer.Insert(e.buffer.EndIter(), "a second text that becomes a link with many glyphs to count")
		e.buffer.SelectRange(e.buffer.StartIter(), e.buffer.EndIter())
		btn := findMenuButton(e.root, "Link")
		if btn == nil {
			t.Error("no Link button")
			return
		}
		btn.Popup()
		entry := findEntry(btn.Popover())
		apply := findButton(btn.Popover(), "Apply")
		if entry == nil || apply == nil {
			t.Error("no address field or Apply in the Link popover")
			return
		}
		entry.SetText("https://example.org/second")
		apply.Emit("clicked")
	})
	waitFor(t, "the new link in the link colour", func() bool {
		return len(e.linkTags) == 2 && linkPixels(e, e.linkSwatch.Color()) > 20
	})
}

func findMenuButton(w gtk.Widgetter, tooltip string) *gtk.MenuButton {
	if b, ok := coreglib.BaseObject(w).Cast().(*gtk.MenuButton); ok && b.TooltipText() == tooltip {
		return b
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if b := findMenuButton(c, tooltip); b != nil {
			return b
		}
	}
	return nil
}

func findEntry(w gtk.Widgetter) *gtk.Entry {
	if e, ok := coreglib.BaseObject(w).Cast().(*gtk.Entry); ok {
		return e
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if e := findEntry(c); e != nil {
			return e
		}
	}
	return nil
}

func findButton(w gtk.Widgetter, label string) *gtk.Button {
	if b, ok := coreglib.BaseObject(w).Cast().(*gtk.Button); ok && b.Label() == label {
		return b
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if b := findButton(c, label); b != nil {
			return b
		}
	}
	return nil
}
