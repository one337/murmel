package connection

import (
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
)

// buttonWithTooltip is the first button on screen below w with this tooltip.
func buttonWithTooltip(w gtk.Widgetter, tooltip string) *gtk.Button {
	if b, ok := w.(*gtk.Button); ok && b.TooltipText() == tooltip && b.Mapped() {
		return b
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if b := buttonWithTooltip(c, tooltip); b != nil {
			return b
		}
	}
	return nil
}

// closeButtons are the buttons on screen below w that close its window, and
// for each whether it stands in the right half of w.
func closeButtons(w gtk.Widgetter) (buttons []*gtk.Button, right []bool) {
	walkButtons(w, func(b *gtk.Button) {
		if !b.Mapped() || !b.HasCSSClass("close") {
			return
		}
		if bounds, ok := b.ComputeBounds(w); ok {
			buttons = append(buttons, b)
			right = append(right, bounds.X() > float32(gtk.BaseWidget(w).Width())/2)
		}
	})
	return buttons, right
}

// Every page has one button to close the dialog, where the desktop puts it
// in windows, also beside the button to go back.
func TestGTKCloseButtonWhereTheDesktopPutsIt(t *testing.T) {
	needGTK(t)
	pages := []struct {
		name string
		open func() (d *adw.Dialog, nav gtk.Widgetter)
	}{
		{"list", func() (*adw.Dialog, gtk.Widgetter) {
			x := openManager(t, editA)
			return x.dialog, x.mgr.nav
		}},
		{"new connection", func() (*adw.Dialog, gtk.Widgetter) {
			x := openManager(t, editA)
			x.clickNew()
			return x.dialog, x.mgr.nav
		}},
		{"link", func() (*adw.Dialog, gtk.Widgetter) {
			x := openManagerFor(t, ui.ConnectRequest{Host: "127.0.0.1", Port: 9, Username: "x"}, editA)
			return x.dialog, x.mgr.nav
		}},
		{"passwords of a connection", func() (*adw.Dialog, gtk.Widgetter) {
			x := openManager(t, editA)
			x.choose(t, editA)
			onMain(func() { x.f.channels.Activate() })
			return x.dialog, x.mgr.nav
		}},
		{"saved passwords", func() (*adw.Dialog, gtk.Widgetter) {
			x := openPasswords(t)
			return x.dialog, x.dialog.Child()
		}},
	}
	for _, layout := range []struct {
		name, value string
		right       bool
	}{
		{"right", "appmenu:close", true},
		{"left", "close,maximize:", false},
	} {
		decorationLayout(t, layout.value)
		for _, p := range pages {
			d, nav := p.open()
			closed := false
			onMain(func() { d.ConnectClosed(func() { closed = true }) })
			var button *gtk.Button
			eventually(t, p.name+": one button to close, "+layout.name, func() (ok bool) {
				onMain(func() {
					// While a page comes in, the one before it shows as well.
					buttons, right := closeButtons(nav)
					if ok = len(buttons) == 1 && right[0] == layout.right; ok {
						button = buttons[0]
					}
				})
				return ok
			})
			onMain(func() { button.Activate() })
			waitUntil(t, p.name+": the dialog to close", func() (gone bool) {
				onMain(func() { gone = closed })
				return gone
			})
		}
	}
}

// decorationLayout sets which buttons windows have, and where, for the test.
func decorationLayout(t *testing.T, layout string) {
	t.Helper()
	onMain(func() {
		s := coreglib.BaseObject(gtk.SettingsGetDefault())
		before := s.ObjectProperty("gtk-decoration-layout")
		s.SetObjectProperty("gtk-decoration-layout", layout)
		t.Cleanup(func() { onMain(func() { s.SetObjectProperty("gtk-decoration-layout", before) }) })
	})
}

// Both pages of the Server Manager have a button that closes it, show the
// banner about the connection, and can get lower than their groups are.
func TestGTKManagerPages(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name string
		req  ui.ConnectRequest
	}{
		{"list", ui.ConnectRequest{}},
		{"form", ui.ConnectRequest{Host: "127.0.0.1", Port: 9, Username: "x"}},
	} {
		x := openManagerFor(t, tt.req, editA, editB, editC)
		closed := false
		onMain(func() {
			x.dialog.ConnectClosed(func() { closed = true })
			page := x.mgr.nav.VisiblePage()
			banner := 0
			for _, b := range x.mgr.banners {
				if gtk.BaseWidget(b).IsAncestor(page) {
					banner++
				}
			}
			if banner != 1 {
				t.Errorf("%s: %d banners on the page, want one", tt.name, banner)
			}
			least, natural, _, _ := page.Measure(gtk.OrientationVertical, managerWidthPx)
			if natural-least < 50 {
				t.Errorf("%s: %d px at least of %d px: the page does not scroll", tt.name, least, natural)
			}
		})
		waitUntil(t, tt.name+": the dialog to close", func() (gone bool) {
			onMain(func() {
				if gone = closed; gone {
					return
				}
				if b, _ := closeButtons(x.mgr.nav.VisiblePage()); len(b) == 1 {
					b[0].Activate()
				}
			})
			return gone
		})
	}
}

// A connection that comes into a list on screen, or gets another address
// there, is pinged at once, not only with the next round.
func TestGTKNewRowsArePingedAtOnce(t *testing.T) {
	needGTK(t)
	servers := make([]*silentServers, 5)
	entry := make([]settings.ServerEntry, len(servers))
	for i := range servers {
		servers[i] = startSilent(t, 1)
		entry[i] = servers[i].entries()[0]
	}
	pinged := func(i int, what string) {
		t.Helper()
		eventually(t, "a ping: "+what, func() bool { n, _ := servers[i].counts(); return n > 0 })
	}
	x := openManager(t, entry[0])
	pinged(0, "the list opened")
	onMain(func() { x.s.add(entry[1]) })
	pinged(1, "a new connection")
	onMain(func() { x.s.replace(accountOf(entry[1]), entry[2]) })
	pinged(2, "a changed address")
	onMain(func() { x.s.insert(entry[3], 0) })
	pinged(3, "a connection back from Undo")
	onMain(func() { x.dialog.ForceClose() })

	s := quickSession(t, entry[0])
	waitUntil(t, "the start page", func() (ok bool) {
		onMain(func() { ok = s.ctrl.quick.pings.ctx != nil })
		return ok
	})
	onMain(func() { s.ctrl.setServers([]settings.ServerEntry{entry[0], entry[4]}) })
	pinged(4, "a new connection on the start page")
}
