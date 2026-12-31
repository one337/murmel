package chat

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The scrollback for the keyboard: every message is one stop for Tab and
// Shift+Tab, the arrow keys move between messages (the list's
// tab-behavior "item"). From a message, Tab reaches its links and images
// and then leaves the list. Enter makes the text selectable and puts the
// focus into it; Escape goes from inside a message back to it, and from
// the message to the message field. Tab into the list comes back to the
// message last focused there, else the newest.

// setupKeyboard wires the list for the keyboard (see above).
func (c *conversation) setupKeyboard() {
	// gotk4 has no setter for it.
	c.list.SetObjectProperty("tab-behavior", gtk.ListTabItem)
	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		return c.onKey(keyval, state)
	})
	c.list.AddController(keys)
	// A press on a message makes its text selectable before the text sees
	// the press, so that the same drag selects it.
	press := gtk.NewGestureClick()
	press.SetButton(0)
	press.SetPropagationPhase(gtk.PhaseCapture)
	press.ConnectPressed(func(_ int, x, y float64) { c.onPress(x, y) })
	c.list.AddController(press)
	c.list.ConnectRealize(c.watchFocus)
	c.list.ConnectUnrealize(c.unwatchFocus)
}

// onKey handles Enter and Escape on a message and Escape inside one.
func (c *conversation) onKey(keyval uint, state gdk.ModifierType) bool {
	if state&gtk.AcceleratorGetDefaultModMask() != 0 {
		return false
	}
	root := c.list.Root()
	if root == nil {
		return false
	}
	focus := root.Focus()
	row := focusedRow(focus, c.list)
	if row == nil || inPopover(focus, row) {
		return false
	}
	onRow := sameWidget(focus, row)
	switch keyval {
	case gdk.KEY_Return, gdk.KEY_KP_Enter, gdk.KEY_ISO_Enter:
		if !onRow {
			return false
		}
		r := c.rowOf(row)
		if r == nil || len(r.texts) == 0 {
			return false
		}
		c.setTextRow(r)
		return row.ChildFocus(gtk.DirTabForward)
	case gdk.KEY_Escape:
		if onRow {
			return c.composer.ed.Focus()
		}
		if !row.GrabFocus() {
			return false
		}
		c.setTextRow(nil)
		return true
	}
	return false
}

// onPress makes the text of the message under the pointer selectable.
func (c *conversation) onPress(x, y float64) {
	if row := focusedRow(c.list.Pick(x, y, gtk.PickDefault), c.list); row != nil {
		if r := c.rowOf(row); r != nil {
			c.setTextRow(r)
		}
	}
}

// setTextRow makes r's text selectable and the text of the message before
// it no longer (nil: none).
func (c *conversation) setTextRow(r *chatRow) {
	if c.textRow == r {
		return
	}
	if c.textRow != nil {
		c.textRow.setTextMode(false)
	}
	c.textRow = r
	if r != nil {
		r.setTextMode(true)
	}
}

func (c *conversation) watchFocus() {
	root := c.list.Root()
	if root == nil {
		return
	}
	c.focusRoot = root
	c.focusWatch = coreglib.BaseObject(root).NotifyProperty("focus-widget", c.focusMoved)
	c.presses = gtk.NewGestureClick()
	c.presses.SetButton(0)
	c.presses.SetPropagationPhase(gtk.PhaseCapture)
	c.presses.ConnectPressed(func(int, float64, float64) {
		// What is pressed takes the focus before the main loop goes on.
		c.pressing = true
		glib.IdleAddPriority(glib.PRIORITY_HIGH, func() { c.pressing = false })
	})
	gtk.BaseWidget(root).AddController(c.presses)
	c.setEntryRow()
}

func (c *conversation) unwatchFocus() {
	if c.focusRoot != nil {
		coreglib.BaseObject(c.focusRoot).HandlerDisconnect(c.focusWatch)
		gtk.BaseWidget(c.focusRoot).RemoveController(c.presses)
		c.focusRoot = nil
	}
}

// focusMoved remembers the message the focus is on; a message the focus
// left is no longer selectable. When a press elsewhere takes the focus from the
// list, selected text stays so until the focus is back: the middle button of
// the mouse pastes it there.
func (c *conversation) focusMoved() {
	var r *chatRow
	if row := focusedRow(c.focusRoot.Focus(), c.list); row != nil {
		r = c.rowOf(row)
	}
	if c.textRow != nil {
		if r == nil && (c.pressing || c.textKept) && c.textRow.selected() {
			c.textKept = true
		} else if c.textRow != r || c.textKept && sameWidget(c.focusRoot.Focus(), r.row) {
			c.setTextRow(nil)
		}
	}
	if r != nil {
		c.textKept = false
		c.lastFocus = r
		return
	}
	c.setEntryRow()
}

// setEntryRow makes the message last focused (else the newest) the one
// Tab goes to, while the focus is outside the list.
func (c *conversation) setEntryRow() {
	root := c.list.Root()
	if root == nil || focusedRow(root.Focus(), c.list) != nil {
		return
	}
	r := c.lastFocus
	if r == nil {
		n := len(c.hist.items)
		if n == 0 {
			return
		}
		r = c.hist.items[n-1]
	}
	if parent := r.row.Parent(); parent == nil || !sameWidget(parent, c.list) {
		return // the list is being built anew
	}
	if cur := c.list.FocusChild(); cur == nil || !sameWidget(cur, r.row) {
		c.list.SetFocusChild(r.row)
	}
}

// forget drops what the keyboard state holds of r (it left the list).
func (c *conversation) forget(r *chatRow) {
	if c.lastFocus == r {
		c.lastFocus = nil
	}
	if c.textRow == r {
		c.textRow = nil
	}
}

// rowOf is the scrollback entry of row (nil if none).
func (c *conversation) rowOf(row *gtk.ListBoxRow) *chatRow {
	if i := row.Index(); i >= 0 && i < len(c.hist.items) && sameWidget(c.hist.items[i].row, row) {
		return c.hist.items[i]
	}
	return nil
}

// focusedRow returns the row of list that holds w, nil if none.
func focusedRow(w gtk.Widgetter, list *gtk.ListBox) *gtk.ListBoxRow {
	listNative := coreglib.BaseObject(list).Native()
	for w != nil {
		parent := gtk.BaseWidget(w).Parent()
		if parent == nil {
			return nil
		}
		if coreglib.BaseObject(parent).Native() == listNative {
			row, _ := coreglib.BaseObject(w).Cast().(*gtk.ListBoxRow)
			return row
		}
		w = parent
	}
	return nil
}

// inPopover reports whether w lies in a popover inside row (a text's
// menu): its keys are its own.
func inPopover(w gtk.Widgetter, row *gtk.ListBoxRow) bool {
	for w != nil && !sameWidget(w, row) {
		if coreglib.BaseObject(w).Type().IsA(gtk.GTypePopover) {
			return true
		}
		w = gtk.BaseWidget(w).Parent()
	}
	return false
}

// sameWidget compares two widgets by their GTK object.
func sameWidget(a, b gtk.Widgetter) bool {
	return coreglib.BaseObject(a).Native() == coreglib.BaseObject(b).Native()
}
