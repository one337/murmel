package chat

import (
	"strings"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/rendertest"
	"github.com/one337/murmel/internal/ui/richtext"
)

// Text in any colour is drawn with a contrast of at least 4.5:1 in every
// place of the chat, in the light and the dark style and with high contrast,
// also right after the style changes while it is shown.
func TestGTKColorsAreReadable(t *testing.T) {
	needGTK(t)
	colors := []string{"#ffff00", "#00ff00", "#ff0000", "#0000ff", "#000080", "#000000", "#ffffff", "#ff8c00", "#808080"}
	html := ""
	for _, c := range colors {
		html += `<p><span style="color:` + c + `">HHHHH</span></p>`
	}
	sm, display := adw.StyleManagerGetDefault(), gdk.DisplayGetDefault()
	var win *adw.Window
	var texts []*gtk.Label
	names := []string{"other", "own", "classic", "welcome", "description", "page", "message field"}
	var field *composer
	onMain(func() {
		sheet, big := gtk.NewCSSProvider(), gtk.NewCSSProvider()
		sheet.LoadFromPath("../../../data/style.css")
		big.LoadFromString(`.big box label, .big textview { font-size: 32px; font-weight: 900; }`)
		gtk.StyleContextAddProviderForDisplay(display, sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		gtk.StyleContextAddProviderForDisplay(display, big, gtk.STYLE_PROVIDER_PRIORITY_USER)
		sm.SetColorScheme(adw.ColorSchemeForceLight)
		t.Cleanup(func() {
			onMain(func() {
				win.Destroy()
				gtk.StyleContextRemoveProviderForDisplay(display, sheet)
				gtk.StyleContextRemoveProviderForDisplay(display, big)
				sm.SetColorScheme(adw.ColorSchemeDefault)
			})
		})

		row := gtk.NewBox(gtk.OrientationHorizontal, 0)
		list := func(r *chatRow, bubbles bool) {
			l := gtk.NewListBox()
			l.AddCSSClass("chat-list")
			if bubbles {
				l.AddCSSClass("bubbles")
			}
			l.Append(r.row)
			row.Append(l)
			texts = append(texts, r.texts[0])
		}
		msg := rowStyle{kind: rowMessage, sender: "anna", blocks: richtext.Parse(html)}
		own := msg
		own.own = true
		list(newBubbleRow(msg, bubbleOpts{namesOnly: true}), true)
		list(newBubbleRow(own, bubbleOpts{namesOnly: true}), true)
		list(newRow(msg, senderOpts{namesOnly: true}), false)
		welcome := msg
		welcome.kind = rowServer
		list(newRow(welcome, senderOpts{}), true)
		info := gtk.NewBox(gtk.OrientationVertical, 0)
		info.AddCSSClass("channel-info")
		box, labels, _ := richtext.BuildText(richtext.Parse(html), richtext.Options{Selectable: true})
		info.Append(box)
		row.Append(info)
		texts = append(texts, labels[0])
		page := newChannelInfo()
		page.set(html)
		page.page.SetHExpand(true)
		row.Append(page.page)
		texts = append(texts, page.pageText.FirstChild().(*gtk.Box).FirstChild().(*gtk.Label))

		field = newComposer()
		field.ed.LoadHTML(html)
		bar := gtk.NewBox(gtk.OrientationVertical, 0)
		bar.AddCSSClass("composer-bar")
		bar.Append(field.root)
		row.Append(bar)
		row.AddCSSClass("big")
		win = adw.NewWindow()
		win.SetDefaultSize(1600, 700)
		win.SetContent(row)
		win.Present()
	})
	waitUntil(t, "the texts", func() bool {
		for _, l := range texts {
			if !l.IsDrawable() || l.Height() < 100 {
				return false
			}
		}
		return field.view.IsDrawable()
	})
	// The desktop's setting, which is this test's own (testguard).
	var desktop *gio.Settings
	onMain(func() {
		if src := gio.SettingsSchemaSourceGetDefault(); src != nil && src.Lookup("org.gnome.desktop.a11y.interface", true) != nil {
			desktop = gio.NewSettings("org.gnome.desktop.a11y.interface")
			t.Cleanup(func() { onMain(func() { desktop.Reset("high-contrast") }) })
		}
	})
	for _, style := range []struct {
		name         string
		dark, strong bool
	}{{"light", false, false}, {"dark", true, false}, {"dark, high contrast", true, true}, {"light, high contrast", false, true}} {
		if style.strong && desktop == nil {
			continue
		}
		onMain(func() {
			scheme := adw.ColorSchemeForceLight
			if style.dark {
				scheme = adw.ColorSchemeForceDark
			}
			sm.SetColorScheme(scheme)
			if desktop != nil {
				desktop.SetBoolean("high-contrast", style.strong)
			}
		})
		waitUntil(t, "the style", func() bool { return sm.Dark() == style.dark && sm.HighContrast() == style.strong })
		settleFrames()
		settleFrames()
		onMain(func() {
			p, ok := rendertest.Draw(win.Content())
			if !ok {
				t.Error("nothing drawn")
				return
			}
			seen := map[string]bool{}
			for i, name := range names {
				area := func(k int) (x, y, w, h int) { return rendertest.TextLine(field.view, k, win.Content()) }
				if i < len(texts) {
					l := texts[i]
					area = func(k int) (x, y, w, h int) {
						r, _ := l.ComputeBounds(win.Content())
						line := l.Height() / len(colors)
						return int(r.X()), int(r.Y()) + k*line, l.Width(), line
					}
					if !strings.Contains(l.Text(), "HHHHH") {
						t.Errorf("%s: text %q", name, l.Text())
					}
				}
				for k, c := range colors {
					x, y, w, h := area(k)
					ratio, text, on := p.Contrast(x-int(p.X0), y-int(p.Y0), w, h)
					if ratio < 4.5 {
						t.Errorf("%s, %s: %s is drawn as %v on %v, %.2f:1", style.name, name, c, text, on, ratio)
					}
					if on[3] != 255 {
						t.Errorf("%s, %s: no background drawn", style.name, name)
					}
					if k == 0 {
						seen[string(on[:])] = true
					}
				}
			}
			if len(seen) < 4 {
				t.Errorf("%s: only %d different backgrounds", style.name, len(seen))
			}
		})
	}
}
