package connection

import (
	"fmt"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/movebar"
	"github.com/one337/murmel/internal/ui/weakref"
)

// A saved connection is moved without dragging as well: "Move…" in its
// menu. Then the arrow keys, Home and End or the arrows of the bar below
// the list move its row, Enter or Done keeps the new place, and Escape or
// Cancel puts the row back. So does whatever else the user turns to: a
// click elsewhere, the focus going there, a menu, a drag, closing the
// dialog. Nothing is stored before the new place is kept.

// rowMove is the saved connection being moved.
type rowMove struct {
	row  *savedRow
	from int    // its place before
	stop func() // ends the watch for the user turning to something else
}

// newMoveBar builds the bar for moving a connection.
func (s *savedList) newMoveBar() *movebar.Bar {
	bar := movebar.New(savedMoveHints(), s.with(func(s *savedList) { s.cancelMove(true) }))
	bar.AddButtons(movebar.Buttons{
		UpName:   i18n.Tr("Move Up"),
		DownName: i18n.Tr("Move Down"),
		Up:       s.with(func(s *savedList) { s.stepMove(-1) }),
		Down:     s.with(func(s *savedList) { s.stepMove(1) }),
		Done:     s.with((*savedList).commitMove),
	})
	return bar
}

// savedMoveHints are the parts of the bar's hint.
func savedMoveHints() []string {
	return []string{
		// TRANSLATORS: Part of the hint shown while moving a saved
		// connection up or down in the list; the parts are joined with
		// " · " and each is kept on one line.
		i18n.Tr("Arrow keys move"),
		// TRANSLATORS: Part of the hint shown while moving a saved
		// connection: Enter keeps the new place.
		i18n.Tr("Enter keeps the place"),
		i18n.Tr("Escape cancels"),
	}
}

// moveWith shows bar while a connection is moved, and takes the keys for it
// on page, which the list and the bar are in.
func (s *savedList) moveWith(page gtk.Widgetter, bar *movebar.Bar) {
	s.moveBar = bar
	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	ws := s.self
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		s := ws.Value()
		return s != nil && s.moving != nil && s.moveKey(keyval, state&gtk.AcceleratorGetDefaultModMask())
	})
	gtk.BaseWidget(page).AddController(keys)

	// A click on another connection only ends the move, it does not connect.
	click := gtk.NewGestureClick()
	click.SetButton(0)
	click.SetPropagationPhase(gtk.PhaseCapture)
	ref := weakref.New(click)
	click.ConnectPressed(func(_ int, x, y float64) {
		s := ws.Value()
		if s == nil || s.moving == nil {
			return
		}
		if w := s.list.Pick(x, y, gtk.PickDefault); w == nil || !within(w, weakref.New(s.moving.row.row)) {
			ref.Do(func(g *gtk.GestureClick) { g.SetState(gtk.EventSequenceClaimed) })
			s.cancelMove(false)
		}
	})
	s.list.AddController(click)
}

// startMove starts moving r.
func (s *savedList) startMove(r *savedRow) {
	s.cancelMove(false)
	if s.moveBar == nil || len(s.rows) < 2 || s.index(r) < 0 || s.dragging != nil {
		return
	}
	s.moving = &rowMove{row: r, from: s.index(r)}
	r.setMoving(true)
	r.row.GrabFocus()
	s.moveBar.Show(fmt.Sprintf(i18n.Tr("Move %s"), displayName(r.entry)))
	s.updateMoveBar()
	row, bar := weakref.New(r.row), weakref.New(s.moveBar.Widget())
	s.moving.stop = movebar.Outside(s.list, func(w gtk.Widgetter) bool {
		return within(w, row) || within(w, bar)
	}, s.with(func(s *savedList) { s.cancelMove(false) }))
	announce(r.row, fmt.Sprintf(i18n.Tr("Moving %s."), displayName(r.entry))+" "+
		strings.Join(savedMoveHints(), ", ")+". "+s.placeText(r))
	s.showMoving()
}

// within reports whether w is the widget of ref or in it.
func within[T gtk.Widgetter](w gtk.Widgetter, ref weakref.Ref[T]) (in bool) {
	ref.Do(func(of T) {
		in = coreglib.BaseObject(w).Native() == coreglib.BaseObject(of).Native() || gtk.BaseWidget(w).IsAncestor(of)
	})
	return in
}

// setMoving marks r as the connection being moved, in the place of its
// More button.
func (r *savedRow) setMoving(on bool) {
	if on {
		r.row.AddCSSClass("moving")
	} else {
		r.row.RemoveCSSClass("moving")
	}
	r.more.SetVisible(!on)
	r.badge.SetVisible(on)
}

// placeText says where r is in the list.
func (s *savedList) placeText(r *savedRow) string {
	// TRANSLATORS: Said by screen readers while a saved connection is moved
	// in the list, for example "Place 3 of 7".
	return fmt.Sprintf(i18n.Tr("Place %[1]d of %[2]d"), s.index(r)+1, len(s.rows))
}

// moveKey handles a key while a connection is being moved; false leaves it
// to whatever has the focus. On the bar's buttons only Escape and Tab do
// something else than usual.
func (s *savedList) moveKey(keyval uint, mods gdk.ModifierType) bool {
	r := s.moving.row
	onRow := r.row.HasFocus()
	switch keyval {
	case gdk.KEY_Escape:
		s.cancelMove(true)
		return true
	case gdk.KEY_Tab, gdk.KEY_KP_Tab, gdk.KEY_ISO_Left_Tab:
		if mods&^gdk.ShiftMask != 0 {
			return false
		}
		// Between the row and the bar: the other rows are not part of it.
		dir := gtk.DirTabForward
		if keyval == gdk.KEY_ISO_Left_Tab || mods&gdk.ShiftMask != 0 {
			dir = gtk.DirTabBackward
		}
		if !s.moveBar.Widget().ChildFocus(dir) {
			r.row.GrabFocus()
		}
		return true
	}
	if !onRow || mods != 0 {
		return false
	}
	switch keyval {
	case gdk.KEY_Up, gdk.KEY_KP_Up:
		s.stepMove(-1)
	case gdk.KEY_Down, gdk.KEY_KP_Down:
		s.stepMove(1)
	case gdk.KEY_Home, gdk.KEY_KP_Home:
		s.moveTo(0)
	case gdk.KEY_End, gdk.KEY_KP_End:
		s.moveTo(len(s.rows) - 1)
	case gdk.KEY_Return, gdk.KEY_KP_Enter, gdk.KEY_ISO_Enter:
		s.commitMove()
	case gdk.KEY_space, gdk.KEY_KP_Space, gdk.KEY_Page_Up, gdk.KEY_KP_Page_Up, gdk.KEY_Page_Down, gdk.KEY_KP_Page_Down,
		gdk.KEY_Left, gdk.KEY_KP_Left, gdk.KEY_Right, gdk.KEY_KP_Right:
		// Not to scroll, connect or leave the row.
	default:
		return false
	}
	return true
}

// stepMove moves the row being moved by one place up (-1) or down (1).
func (s *savedList) stepMove(step int) {
	if s.moving != nil {
		s.moveTo(s.index(s.moving.row) + step)
	}
}

// moveTo puts the row being moved at index to and says where it is.
func (s *savedList) moveTo(to int) {
	r := s.moving.row
	if to < 0 || to >= len(s.rows) {
		return
	}
	s.place(r, to)
	s.updateMoveBar()
	s.showMoving()
	announce(r.row, s.placeText(r))
}

// updateMoveBar turns off the arrow that leads nowhere; the focus does not
// stay on it.
func (s *savedList) updateMoveBar() {
	at := s.index(s.moving.row)
	s.moveBar.SetEnds(at == 0, at == len(s.rows)-1, func() { s.moving.row.row.GrabFocus() })
}

// showMoving scrolls the page to the row being moved, once it has its new
// place. At once: a next step while GTK still scrolled smoothly would be
// reckoned from where the page is just then, and the row be lost from view.
func (s *savedList) showMoving() {
	if s.scroll == nil {
		return
	}
	ws, frames := s.self, 0
	s.scroll.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		if frames++; frames < 2 { // the first comes before the layout
			return true
		}
		s := ws.Value()
		if s == nil || s.moving == nil {
			return false
		}
		if at, ok := s.moving.row.row.ComputeBounds(s.scroll); ok {
			adj := s.scroll.VAdjustment()
			top := adj.Value() + float64(at.Y())
			adj.SetValue(max(min(adj.Value(), top), top+float64(at.Height())-adj.PageSize()))
		}
		return false
	})
}

// endMove ends moving; the row stays where it is.
func (s *savedList) endMove() *rowMove {
	m := s.moving
	s.moving = nil
	m.stop()
	m.row.setMoving(false)
	s.moveBar.Hide()
	return m
}

// cancelMove puts the row being moved back; with back the focus returns to
// it.
func (s *savedList) cancelMove(back bool) {
	if s.moving == nil {
		return
	}
	if back {
		s.moving.row.row.GrabFocus() // before the bar goes with the focus
	}
	m := s.endMove()
	s.place(m.row, m.from)
	announce(m.row.row, i18n.Tr("Moving cancelled"))
}

// commitMove keeps the new place of the row being moved.
func (s *savedList) commitMove() {
	if s.moving == nil {
		return
	}
	s.moving.row.row.GrabFocus()
	m := s.endMove()
	to := s.index(m.row)
	if to == m.from {
		announce(m.row.row, i18n.Tr("Not moved"))
		return
	}
	s.store(m.row, m.from)
	// TRANSLATORS: Said by screen readers after a saved connection was
	// moved: its name, then its place, for example "Place 3 of 7".
	announce(m.row.row, fmt.Sprintf(i18n.Tr("%[1]s moved. %[2]s"), displayName(m.row.entry), s.placeText(m.row)))
}

// moveSoon starts moving r once its menu is gone and has given the focus
// back.
func (s *savedList) moveSoon(r *savedRow) { glib.IdleAdd(s.withRow(r, (*savedList).startMove)) }
