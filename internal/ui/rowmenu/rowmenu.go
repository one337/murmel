// Package rowmenu opens the context menus of list rows the same way
// everywhere: a right click, a long press on touch screens, and the Menu
// key or Shift+F10 on the focused row.
package rowmenu

import (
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
// Shift+F10 too (see IsMenuKey), as context menus do.
func Attach(row gtk.Widgetter, menu func(x, y float64)) {
	g := gtk.NewGestureClick()
	g.SetButton(gdk.BUTTON_SECONDARY)
	g.ConnectPressed(func(_ int, x, y float64) { menu(x, y) })
	gtk.BaseWidget(row).AddController(g)

	hold := gtk.NewGestureLongPress()
	hold.SetTouchOnly(true)
	self := weakref.New(hold)
	hold.ConnectPressed(func(x, y float64) {
		self.Do(func(hold *gtk.GestureLongPress) { hold.SetState(gtk.EventSequenceClaimed) })
		menu(x, y)
	})
	gtk.BaseWidget(row).AddController(hold)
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
