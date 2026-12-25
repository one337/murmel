package chat

import (
	"strings"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/ui/rendertest"
	"github.com/one337/murmel/internal/ui/richtext"
)

// Selected text in a list has the background of other selected text and is
// as readable, also with high contrast.
func TestGTKSelectedListIsReadable(t *testing.T) {
	needGTK(t)
	parts := []string{`HHHHH`, `<a href="https://example.org/">HHHHH</a>`, `<font color="#ffff00">HHHHH</font>`, `<font color="#0000ff">HHHHH</font>`}
	list := "<ul><li>" + strings.Join(parts, "</li><li>") + "</li></ul>"
	plain := "<p>" + strings.Join(parts, "</p><p>") + "</p>"
	sm, display := adw.StyleManagerGetDefault(), gdk.DisplayGetDefault()
	var win *adw.Window
	// The desktop's setting, which is this test's own (testguard).
	var desktop *gio.Settings
	var rows []*chatRow // list and plain of others, then one's own
	onMain(func() {
		sheet, big := gtk.NewCSSProvider(), gtk.NewCSSProvider()
		sheet.LoadFromPath("../../../data/style.css")
		big.LoadFromString(`.big box label, .big textview { font-size: 32px; font-weight: 900; } label link { text-decoration: none; }`)
		gtk.StyleContextAddProviderForDisplay(display, sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		gtk.StyleContextAddProviderForDisplay(display, big, gtk.STYLE_PROVIDER_PRIORITY_USER)
		if src := gio.SettingsSchemaSourceGetDefault(); src != nil && src.Lookup("org.gnome.desktop.a11y.interface", true) != nil {
			desktop = gio.NewSettings("org.gnome.desktop.a11y.interface")
		}
		box := gtk.NewBox(gtk.OrientationHorizontal, 0)
		box.AddCSSClass("big")
		for i, html := range []string{list, plain, list, plain} {
			r := newBubbleRow(rowStyle{kind: rowMessage, sender: "anna", own: i > 1, blocks: richtext.Parse(html)}, bubbleOpts{namesOnly: true})
			l := gtk.NewListBox()
			l.AddCSSClass("chat-list")
			l.AddCSSClass("bubbles")
			l.Append(r.row)
			box.Append(l)
			r.setTextMode(true)
			rows = append(rows, r)
		}
		win = adw.NewWindow()
		win.SetDefaultSize(1600, 500)
		win.SetContent(box)
		win.Present()
		t.Cleanup(func() {
			onMain(func() {
				win.Destroy()
				gtk.StyleContextRemoveProviderForDisplay(display, sheet)
				gtk.StyleContextRemoveProviderForDisplay(display, big)
				sm.SetColorScheme(adw.ColorSchemeDefault)
				if desktop != nil {
					desktop.Reset("high-contrast")
				}
			})
		})
	})
	waitUntil(t, "the window", func() bool { return win.IsActive() })

	type look struct {
		ratio float64
		on    [4]byte
	}
	// selected is how each part of the message looks when all is selected.
	selected := func(r *chatRow) (out []look) {
		onMain(func() {
			v := findWidget(r.row, func(w gtk.Widgetter) bool { return gtk.BaseWidget(w).HasCSSClass("rich-select") })
			if v != nil {
				gtk.BaseWidget(v).GrabFocus()
				gtk.BaseWidget(v).Cast().(*gtk.TextView).Emit("select-all", true)
				return
			}
			r.texts[0].GrabFocus()
			r.texts[0].SelectRegion(0, -1)
		})
		settleFrames()
		settleFrames()
		onMain(func() {
			p, _ := rendertest.Draw(win.Content())
			var walk func(w gtk.Widgetter)
			walk = func(w gtk.Widgetter) {
				if l, ok := gtk.BaseWidget(w).Cast().(*gtk.Label); ok {
					at, _ := l.ComputeBounds(win.Content())
					ox, oy := l.LayoutOffsets()
					for i := 0; ; i++ {
						k := strings.Index(l.Text()[i:], "HHHHH")
						if k < 0 {
							break
						}
						i += k
						a, b := l.Layout().IndexToPos(i), l.Layout().IndexToPos(i+4)
						ratio, _, on := p.Contrast(int(at.X()-p.X0)+max(ox, 0)+a.X()/pango.SCALE, int(at.Y()-p.Y0)+max(oy, 0)+a.Y()/pango.SCALE,
							(b.X()+b.Width()-a.X())/pango.SCALE, a.Height()/pango.SCALE)
						out = append(out, look{ratio, on})
						i += 4
					}
				}
				for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
					walk(c)
				}
			}
			walk(r.row)
		})
		return out
	}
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
		for i := 0; i < len(rows); i += 2 {
			list, plain := selected(rows[i]), selected(rows[i+1])
			if len(list) != len(parts) || len(plain) != len(parts) {
				t.Fatalf("%d and %d parts", len(list), len(plain))
			}
			for k := range parts {
				if list[k].on != plain[k].on {
					t.Errorf("%s, row %d, %s: selected on %v, other text on %v", style.name, i, parts[k], list[k].on, plain[k].on)
				}
				if list[k].ratio < min(plain[k].ratio, 4.5)-0.05 {
					t.Errorf("%s, row %d, %s: %.2f:1, other text %.2f:1", style.name, i, parts[k], list[k].ratio, plain[k].ratio)
				}
			}
			if list[0].ratio < 7 {
				t.Errorf("%s, row %d: %.2f:1", style.name, i, list[0].ratio)
			}
		}
	}
}
