// Package rowmenu opens the context menus of list rows the same way
// everywhere: a right click, a long press on touch screens, and the Menu
// key or Shift+F10 on the focused row. Text views with a menu of their own
// open it the same ways (AttachText).
package rowmenu

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/weakref"
)

// Attach opens the row's menu on a right click and, on touch screens, on
// a long press (touch only, like GTK's own widgets), at the point of the
// click. The long press claims the touch, so it does not also count as a
// tap. The row does not claim a popup for assistive technologies: that
// would say activating it opens one. The menu opens with the Menu key or
// Shift+F10 too (see IsMenuKey), as context menus do. A long press on one
// of drags, the parts of the row that drag it, opens no menu and is left to
// the drag.
func Attach(row gtk.Widgetter, menu func(x, y float64), drags ...gtk.Widgetter) {
	g := gtk.NewGestureClick()
	g.SetButton(gdk.BUTTON_SECONDARY)
	g.ConnectPressed(func(_ int, x, y float64) { menu(x, y) })
	gtk.BaseWidget(row).AddController(g)

	hold := gtk.NewGestureLongPress()
	hold.SetTouchOnly(true)
	self, r := weakref.New(hold), weakref.New(gtk.BaseWidget(row))
	var handles []weakref.Ref[*gtk.Widget]
	for _, d := range drags {
		handles = append(handles, weakref.New(gtk.BaseWidget(d)))
	}
	hold.ConnectPressed(func(x, y float64) {
		if onHandle(r, handles, x, y) {
			return
		}
		self.Do(func(hold *gtk.GestureLongPress) { hold.SetState(gtk.EventSequenceClaimed) })
		menu(x, y)
	})
	gtk.BaseWidget(row).AddController(hold)
}

// onHandle reports whether the point x, y of row is on one of handles.
func onHandle(row weakref.Ref[*gtk.Widget], handles []weakref.Ref[*gtk.Widget], x, y float64) (on bool) {
	row.Do(func(row *gtk.Widget) {
		picked := row.Pick(x, y, gtk.PickDefault)
		if picked == nil {
			return
		}
		p := gtk.BaseWidget(picked)
		for _, h := range handles {
			h.Do(func(h *gtk.Widget) {
				on = on || coreglib.BaseObject(p).Native() == coreglib.BaseObject(h).Native() || p.IsAncestor(h)
			})
		}
	})
	return on
}

// AttachText opens a text view's own context menu in place of the one GTK
// builds into the view, the ways GTK opens that one: a right click and, on
// touch screens, a long press at the point of the click; the Menu key or
// Shift+F10 at the text cursor. The gestures and the keys come before the
// view's own (capture phase) and take the event, so the built-in menu never
// opens. menu gets the area to point at, in the view's coordinates, and
// whether that is where the pointer or finger is (else the text cursor).
func AttachText(view *gtk.TextView, menu func(at gdk.Rectangle, pointer bool)) {
	point := func(x, y float64) gdk.Rectangle { return gdk.NewRectangle(int(x), int(y), 1, 1) }

	click := gtk.NewGestureClick()
	click.SetButton(gdk.BUTTON_SECONDARY)
	click.SetPropagationPhase(gtk.PhaseCapture)
	c := weakref.New(click)
	click.ConnectPressed(func(_ int, x, y float64) {
		c.Do(func(g *gtk.GestureClick) { g.SetState(gtk.EventSequenceClaimed) })
		menu(point(x, y), true)
	})
	view.AddController(click)

	hold := gtk.NewGestureLongPress()
	hold.SetTouchOnly(true)
	hold.SetPropagationPhase(gtk.PhaseCapture)
	h := weakref.New(hold)
	hold.ConnectPressed(func(x, y float64) {
		h.Do(func(g *gtk.GestureLongPress) { g.SetState(gtk.EventSequenceClaimed) })
		menu(point(x, y), true)
	})
	view.AddController(hold)

	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	v := weakref.New(view)
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		if !IsMenuKey(keyval, state) {
			return false
		}
		v.Do(func(view *gtk.TextView) { menu(TextCursor(view), false) })
		return true
	})
	view.AddController(keys)
}

// TextCursor is the area of the view's text cursor, in the view's
// coordinates.
func TextCursor(view *gtk.TextView) gdk.Rectangle {
	b := view.Buffer()
	loc := view.IterLocation(b.IterAtMark(b.GetInsert()))
	x, y := view.BufferToWindowCoords(gtk.TextWindowWidget, loc.X(), loc.Y())
	return gdk.NewRectangle(x, y, 1, max(1, loc.Height()))
}

// IsMenuKey reports whether a key press opens the context menu of the
// focused row: the Menu key, or Shift+F10.
func IsMenuKey(keyval uint, state gdk.ModifierType) bool {
	mods := state & (gdk.ShiftMask | gdk.ControlMask | gdk.AltMask | gdk.SuperMask)
	return keyval == gdk.KEY_Menu && mods == 0 || keyval == gdk.KEY_F10 && mods == gdk.ShiftMask
}

// PopupAt shows menu pointing at the area at of row. The menu leaves the
// row when it closes, or at the latest when the row leaves the window
// (a row replaced while its menu is open): a row must not be freed with a
// menu still on it.
func PopupAt(row gtk.Widgetter, menu *gtk.PopoverMenu, at gdk.Rectangle) {
	popup(row, &menu.Popover, &at)
}

// PopoverAt shows pop pointing at row, for rows that open a popover when
// activated. Like PopupAt, the popover leaves the row when it closes, or
// at the latest when the row leaves the window.
func PopoverAt(row gtk.Widgetter, pop *gtk.Popover) {
	popup(row, pop, nil)
}

// popup shows pop on row, pointing at the area at of it (nil: all of it).
func popup(row gtk.Widgetter, pop *gtk.Popover, at *gdk.Rectangle) {
	pop.SetParent(row)
	if at != nil {
		pop.SetPointingTo(at)
	}
	m, r := weakref.New(pop), weakref.New(gtk.BaseWidget(row))
	leave := func() { m.Do(func(p *gtk.Popover) { p.Unparent() }) }
	unrealized := gtk.BaseWidget(row).ConnectUnrealize(leave)
	pop.ConnectClosed(func() {
		r.Do(func(w *gtk.Widget) { w.HandlerDisconnect(unrealized) })
		// After the chosen action ran: it may still need the popover.
		glib.IdleAdd(func() bool {
			leave()
			return false
		})
	})
	pop.Popup()
}
