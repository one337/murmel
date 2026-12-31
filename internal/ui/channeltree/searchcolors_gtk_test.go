package channeltree

import (
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/rendertest"
)

// desktopSettings are the desktop's settings for the look, which are this
// test program's own (testguard); nil where there are none.
func desktopSettings(schema, key string) *gio.Settings {
	src := gio.SettingsSchemaSourceGetDefault()
	if src == nil {
		return nil
	}
	if s := src.Lookup(schema, true); s == nil || !s.HasKey(key) {
		return nil
	}
	return gio.NewSettings(schema)
}

// colorful is how far a colour is from grey.
func colorful(c [4]byte) int { return int(max(c[0], c[1], c[2])) - int(min(c[0], c[1], c[2])) }

// During a search one's own channel, dimmed or not, and one's own name are
// easy to read in every accent colour, also as the chat target, and one's own
// name stands out from the others'. Dimmed, the channel is paler than found.
func TestGTKOwnRowsAreReadableInASearch(t *testing.T) {
	needGTK(t)
	appStyle(t, `.big { background-color: var(--sidebar-bg-color); color: var(--sidebar-fg-color); }
		.big label.channel-name, .big label.user-name { font-size: 32px; }`)
	const name = "HHHHHHHH"
	tree, _ := bigTree(t, bus.Connected{SelfSession: 1, ChannelListeners: true,
		Channels: []bus.ChannelInfo{{Name: "Root"}, {ID: 1, Name: name}, {ID: 2, Name: "Zoo", Position: 1}},
		Users:    []bus.UserInfo{{Session: 1, Name: name, Channel: 1, Listening: []uint32{2}}, {Session: 2, Name: name, Channel: 1}, {Session: 3, Name: "Zoe", Channel: 1}}})
	sm := adw.StyleManagerGetDefault()
	var contrast *gio.Settings
	var accent *gtk.CSSProvider // in place of the system's
	onMain(func() {
		contrast = desktopSettings("org.gnome.desktop.a11y.interface", "high-contrast")
		tree.outer.AddCSSClass("big")
		win := tree.list.Root().Cast().(*gtk.Window)
		win.SetSizeRequest(600, 460)
		accent = gtk.NewCSSProvider()
		gtk.StyleContextAddProviderForDisplay(gdk.DisplayGetDefault(), accent, gtk.STYLE_PROVIDER_PRIORITY_USER)
	})
	t.Cleanup(func() {
		onMain(func() {
			sm.SetColorScheme(adw.ColorSchemeDefault)
			if contrast != nil {
				contrast.Reset("high-contrast")
			}
			gtk.StyleContextRemoveProviderForDisplay(gdk.DisplayGetDefault(), accent)
		})
	})
	channel, me, other, ear := rowID{id: 1}, rowID{user: true, id: 1}, rowID{user: true, id: 2}, listenerRowID(1, 2)
	search := func(text string, row rowID) {
		onMain(func() {
			tree.ShowSearch(true)
			tree.search.entry.SetText(text)
			tree.searchFor(text)
			tree.setExpanded(1, true)
			if row == ear {
				tree.setExpanded(2, true)
			}
		})
		waitFor(t, "the rows", func() bool {
			r := tree.rowFor(row)
			return r != nil && r.Mapped() && r.Width() > 0 && !tree.rebuildPending
		})
	}
	label := func(id rowID) *gtk.Label {
		switch {
		case id.listener:
			return tree.listenerRows[listenerKey{1, 2}].name
		case id.user:
			return tree.userRows[id.id].name
		}
		return tree.channelRows[1].name
	}
	frame := func() {
		done := false
		onMain(func() {
			tree.outer.QueueDraw()
			tree.outer.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool { done = true; return false })
		})
		waitFor(t, "a frame", func() bool { return done })
	}
	type look struct {
		dark, strong bool
		accent       adw.AccentColor
	}
	var looks []look
	for a := adw.AccentColorBlue; a <= adw.AccentColorSlate; a++ {
		looks = append(looks, look{false, false, a}, look{true, false, a})
		if contrast != nil {
			looks = append(looks, look{false, true, a}, look{true, true, a})
		}
	}
	for _, l := range looks {
		onMain(func() {
			scheme := adw.ColorSchemeForceLight
			if l.dark {
				scheme = adw.ColorSchemeForceDark
			}
			sm.SetColorScheme(scheme)
			if contrast != nil {
				contrast.SetBoolean("high-contrast", l.strong)
			}
			accent.LoadFromString(":root { --accent-bg-color: " + adw.AccentColorToRGBA(l.accent).String() +
				"; --accent-color: " + adw.AccentColorToStandaloneRGBA(l.accent, l.dark).String() + "; }")
		})
		waitFor(t, "the style", func() bool { return sm.Dark() == l.dark && sm.HighContrast() == l.strong })
		draw := func(id rowID, target bool) (ratio float64, text [4]byte) {
			onMain(func() {
				tree.markTarget(rowID{id: 0})
				if target {
					tree.markTarget(id)
				}
			})
			frame()
			frame()
			onMain(func() {
				p, _ := rendertest.Draw(tree.outer)
				at := label(id)
				b, _ := at.ComputeBounds(tree.outer)
				ratio, text, _ = p.Contrast(int(b.X()-p.X0), int(b.Y()-p.Y0), at.Width(), at.Height())
			})
			return ratio, text
		}
		for _, target := range []bool{false, true} {
			search("hhh", me)
			found, foundText := draw(channel, target)
			own, ownText := draw(me, target)
			_, otherText := draw(other, target)
			search("z", ear)
			dimmed, dimmedText := draw(channel, target)
			listener, _ := draw(ear, target)
			if min(found, dimmed, listener, own) < 4.5 {
				t.Errorf("%+v, target %v: channel %.2f:1, dimmed %.2f:1, own name %.2f:1, listening %.2f:1", l, target, found, dimmed, own, listener)
			}
			if colorful(foundText) <= colorful(dimmedText) {
				t.Errorf("%+v, target %v: the dimmed channel %v is no paler than found %v", l, target, dimmedText, foundText)
			}
			if ownText == otherText {
				t.Errorf("%+v, target %v: one's own name has the colour of the others'", l, target)
			}
			onMain(func() {
				if w := label(ear).PangoContext().FontDescription().Weight(); w != pango.WeightNormal {
					t.Errorf("one's own name where one listens in has weight %v", w)
				}
			})
		}
	}
}
