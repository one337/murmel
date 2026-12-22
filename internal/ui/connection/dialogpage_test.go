package connection

import (
	"testing"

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
				if b := buttonWithTooltip(x.mgr.nav.VisiblePage(), "Close"); b != nil {
					b.Activate()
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
