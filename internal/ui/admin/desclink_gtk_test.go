package admin

import (
	"strings"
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
	pix, ok := rendertest.Draw(e.ed.View())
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
	var win *adw.Window
	onMain(func() {
		sheet.LoadFromPath("../../../data/style.css")
		gtk.StyleContextAddProviderForDisplay(display, sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		sm.SetColorScheme(adw.ColorSchemeForceLight)
		e = newDescEditor(`<p>Rules: <a href="https://example.org/rules">a site with a long link text that runs on and on, so that enough of its glyphs are drawn</a></p>`, 0)
		win = adw.NewWindow()
		win.SetDefaultSize(700, 500)
		win.SetContent(e.root)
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
		light = linkColor(e)
		return e.ed.View().Mapped() && linkPixels(e, light) > 20
	})
	onMain(func() { sm.SetColorScheme(adw.ColorSchemeForceDark) })
	time.Sleep(200 * time.Millisecond)
	waitFor(t, "the link in the dark style's link colour", func() bool {
		dark := linkColor(e)
		return dark != nil && dark.String() != light.String() && linkPixels(e, dark) > 20
	})

	// A link set while the editor is shown (menu: Insert Link…, address,
	// Insert) has the link colour too.
	onMain(func() {
		e.ed.Buffer().SetText("")
		e.ed.Buffer().Insert(e.ed.Buffer().EndIter(), "a second text that becomes a link with many glyphs to count")
		e.ed.Buffer().SelectRange(e.ed.Buffer().StartIter(), e.ed.Buffer().EndIter())
		if !e.ed.View().ActivateAction("richedit.insert-link", nil) {
			t.Error("no menu entry Insert Link")
		}
	})
	waitFor(t, "the link dialog", func() bool { return win.VisibleDialog() != nil })
	onMain(func() {
		d := win.VisibleDialog()
		addr := findEntryRow(d, "Address")
		insert := findButton(d, "_Insert")
		if addr == nil || insert == nil {
			t.Error("no address field or Insert in the link dialog")
			return
		}
		addr.SetText("https://example.org/second")
		insert.Emit("clicked")
	})
	// The selection stays after the dialog; its highlight would cover the
	// link colour.
	waitFor(t, "the link dialog closed", func() bool { return win.VisibleDialog() == nil })
	onMain(func() { e.ed.Buffer().PlaceCursor(e.ed.Buffer().EndIter()) })
	waitFor(t, "the new link in the link colour", func() bool {
		return strings.Contains(e.HTML(), `href="https://example.org/second"`) && linkPixels(e, linkColor(e)) > 20
	})

}

func findEntryRow(w gtk.Widgetter, title string) *adw.EntryRow {
	if r, ok := coreglib.BaseObject(w).Cast().(*adw.EntryRow); ok && r.Title() == title {
		return r
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if r := findEntryRow(c, title); r != nil {
			return r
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

// Links follow a switch between light and dark that happens while the
// editor is not shown (its window hidden): shown again, they are in the
// new style's link colour, as libadwaita gives it, not the old one.
func TestGTKDescriptionLinksFollowAStyleSwitchWhileHidden(t *testing.T) {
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
	// The link colour libadwaita gives the current style.
	styleLink := func() *gdk.RGBA { return adw.AccentColorToStandaloneRGBA(sm.AccentColor(), sm.Dark()) }
	waitFor(t, "the link in the light style's link colour", func() bool {
		return e.ed.View().Mapped() && linkPixels(e, styleLink()) > 20
	})
	for _, s := range []struct {
		name   string
		scheme adw.ColorScheme
		dark   bool
	}{{"dark", adw.ColorSchemeForceDark, true}, {"light", adw.ColorSchemeForceLight, false}} {
		onMain(func() { win.SetVisible(false) })
		waitFor(t, "the window to hide", func() bool { return !e.ed.View().Mapped() })
		onMain(func() { sm.SetColorScheme(s.scheme) })
		waitFor(t, "the "+s.name+" style", func() bool { return sm.Dark() == s.dark })
		onMain(func() { win.Present() })
		waitFor(t, "the link in the "+s.name+" style's link colour after showing again", func() bool {
			return e.ed.View().Mapped() && linkPixels(e, styleLink()) > 20
		})
	}
}

// The same in a narrow window, where the editor and the preview are tabs:
// a style switch while the Preview tab is shown, then back to Edit.
func TestGTKDescriptionLinksFollowAStyleSwitchOnThePreviewTab(t *testing.T) {
	needGTK(t)
	display := gdk.DisplayGetDefault()
	sheet := gtk.NewCSSProvider()
	sm := adw.StyleManagerGetDefault()
	var e *descEditor
	var win *gtk.Window
	var tabs *adw.ViewStack
	onMain(func() {
		sheet.LoadFromPath("../../../data/style.css")
		gtk.StyleContextAddProviderForDisplay(display, sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		sm.SetColorScheme(adw.ColorSchemeForceLight)
		e = newDescEditor(`<p>Rules: <a href="https://example.org/rules">a site with a long link text that runs on and on, so that enough of its glyphs are drawn</a></p>`, 0)
		e.setNarrow(true)
		win = gtk.NewWindow()
		win.SetDefaultSize(360, 500)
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
	styleLink := func() *gdk.RGBA { return adw.AccentColorToStandaloneRGBA(sm.AccentColor(), sm.Dark()) }
	waitFor(t, "the tabs", func() bool {
		tabs, _ = coreglib.BaseObject(findType(e.root, "AdwViewStack")).Cast().(*adw.ViewStack)
		return tabs != nil && e.ed.View().Mapped() && linkPixels(e, styleLink()) > 20
	})
	for _, s := range []struct {
		name   string
		scheme adw.ColorScheme
		dark   bool
	}{{"dark", adw.ColorSchemeForceDark, true}, {"light", adw.ColorSchemeForceLight, false}} {
		onMain(func() { tabs.SetVisibleChildName("preview") })
		waitFor(t, "the Preview tab", func() bool { return !e.ed.View().Mapped() })
		onMain(func() { sm.SetColorScheme(s.scheme) })
		waitFor(t, "the "+s.name+" style", func() bool { return sm.Dark() == s.dark })
		onMain(func() { tabs.SetVisibleChildName("edit") })
		waitFor(t, "the link in the "+s.name+" style's link colour back on the Edit tab", func() bool {
			return e.ed.View().Mapped() && linkPixels(e, styleLink()) > 20
		})
	}
}

// linkColor is the colour of links, which the first swatch has.
func linkColor(e *descEditor) *gdk.RGBA {
	return gtk.BaseWidget(e.ed.Swatch().FirstChild()).Color()
}
