package connection

import (
	"slices"
	"strings"
	"weak"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/dragicon"
	"github.com/one337/murmel/internal/ui/movebar"
	"github.com/one337/murmel/internal/ui/rowmenu"
	"github.com/one337/murmel/internal/ui/secrets"
	"github.com/one337/murmel/internal/ui/weakref"
)

// savedAutoScrollEdgePx is the band at the top and bottom of the saved
// list in which a dragged row scrolls the list; savedAutoScrollStepPx is
// the distance per frame at the very edge.
const (
	savedAutoScrollEdgePx = 40
	savedAutoScrollStepPx = 12
)

// savedList is the "Saved Connections" group of the Server Manager. Its
// order is the user's: rows are dragged by their handle or moved with their
// menu, and a new place is stored right away. It lives as long as the
// dialog (weakref.Owned); the closures of its widgets reach it and its rows
// through weak pointers.
type savedList struct {
	self  weak.Pointer[savedList]
	c     *Controller
	edit  func(settings.ServerEntry) // opens the form for a saved connection
	group *adw.PreferencesGroup
	list  *gtk.ListBox
	rows  []*savedRow // in list order, mirrors the setting

	pings *pinger

	toasts    weakref.Ref[*adw.ToastOverlay] // the dialog's
	hasToasts bool
	dialog    weakref.Ref[*adw.Dialog]
	closed    bool // the dialog is closed
	// pending is the rows forgotten while the dialog is open whose Undo
	// toast may still be up; closing the dialog finishes them.
	pending []*forgotten

	dragging *savedRow           // the row being dragged, nil otherwise
	scroll   *gtk.ScrolledWindow // the page the list scrolls with
	speed    float64             // auto-scroll per frame while dragging near an edge
	ticking  bool
	narrow   bool

	// moving is the connection being moved without dragging, nil otherwise;
	// moveBar shows meanwhile (see savedmove.go).
	moving  *rowMove
	moveBar *movebar.Bar
}

// savedRow is a row of the list: a serverRow with a handle to drag it, a
// menu and a mark on the account connected right now.
type savedRow struct {
	*serverRow
	// menu is what its More button and a right click offer, actions what
	// the entries do; move is one of them.
	menu    *gio.Menu
	actions *gio.SimpleActionGroup
	move    *gio.SimpleAction
	more    *gtk.MenuButton
	active  *gtk.Image // shown on the account connected right now
	badge   *gtk.Image // shown while the connection is being moved
}

// savedServersGroup lists the saved connections of dialog; the group is
// hidden while there are none. Activating a row connects.
func (c *Controller) savedServersGroup(dialog *adw.Dialog) *savedList {
	servers := c.settings.Servers()
	s := &savedList{c: c}
	s.self = weakref.Owned(dialog, s)
	s.dialog = weakref.New(dialog)
	dialog.ConnectClosed(s.with((*savedList).finishPending))
	s.group = adw.NewPreferencesGroup()
	s.group.SetTitle(i18n.Tr("Saved Connections"))
	s.list = gtk.NewListBox()
	s.list.AddCSSClass("boxed-list")
	s.list.AddCSSClass("saved-connections")
	s.list.SetSelectionMode(gtk.SelectionNone)
	s.group.Add(s.list)

	for _, e := range servers {
		r := s.newRow(e)
		s.rows = append(s.rows, r)
		s.list.Append(r.row)
	}
	s.updateActions()
	s.group.SetVisible(len(s.rows) > 0)

	ws := s.self
	s.pings = c.pingWhileShown(s.group, func() []*serverRow {
		if s := ws.Value(); s != nil {
			return s.serverRows()
		}
		return nil
	})
	return s
}

// scrollWith makes a row dragged near the top or bottom edge of scroll,
// which the list is in, scroll it.
func (s *savedList) scrollWith(scroll *gtk.ScrolledWindow) {
	s.scroll = scroll
	motion := gtk.NewDropControllerMotion()
	ws := s.self
	motion.ConnectMotion(func(_, y float64) {
		if s := ws.Value(); s != nil {
			s.autoScroll(y)
		}
	})
	motion.ConnectLeave(s.with(func(s *savedList) { s.speed = 0 }))
	scroll.AddController(motion)
}

// setNarrow puts the rows' user counts above their marks (narrow) or
// beside them.
func (s *savedList) setNarrow(narrow bool) {
	s.narrow = narrow
	for _, r := range s.rows {
		r.setNarrow(narrow)
	}
}

// keepClicks takes the clicks on handle, which drags its row, so that they
// do not activate the row.
func keepClicks(handle *gtk.Image) {
	click := gtk.NewGestureClick()
	ref := weakref.New(click)
	click.ConnectReleased(func(int, float64, float64) {
		ref.Do(func(g *gtk.GestureClick) { g.SetState(gtk.EventSequenceClaimed) })
	})
	handle.AddController(click)
}

// rowFor returns the row of the account k, or nil.
func (s *savedList) rowFor(k secrets.Key) *savedRow {
	for _, r := range s.rows {
		if sameAccount(r.entry, k.Host, k.Port, k.Username) {
			return r
		}
	}
	return nil
}

// replace shows e in the row of the account old; a changed address is
// pinged anew.
func (s *savedList) replace(old secrets.Key, e settings.ServerEntry) {
	r := s.rowFor(old)
	if r == nil {
		return
	}
	moved := !strings.EqualFold(r.entry.Host, e.Host) || r.entry.Port != e.Port
	r.setEntry(e)
	if moved {
		r.version.Store(0)
		r.checking()
		s.pings.ping(r.serverRow)
	}
}

// add appends a row for e and pings its server.
func (s *savedList) add(e settings.ServerEntry) {
	s.cancelMove(false)
	r := s.newRow(e)
	s.rows = append(s.rows, r)
	s.list.Append(r.row)
	s.updateActions()
	s.group.SetVisible(true)
	s.pings.ping(r.serverRow)
}

// with returns a callback that runs fn with the list while it exists.
func (s *savedList) with(fn func(s *savedList)) func() {
	ws := s.self
	return func() {
		if s := ws.Value(); s != nil {
			fn(s)
		}
	}
}

// withRow is with for a row of the list.
func (s *savedList) withRow(r *savedRow, fn func(s *savedList, r *savedRow)) func() {
	ws, wr := s.self, weak.Make(r)
	return func() {
		if s, r := ws.Value(), wr.Value(); s != nil && r != nil {
			fn(s, r)
		}
	}
}

// markConnected marks the row of the account connected right now (ok
// false: none).
func (s *savedList) markConnected(host string, port int, username string, ok bool) {
	for _, r := range s.rows {
		r.active.SetVisible(ok && sameAccount(r.entry, host, port, username))
	}
}

// serverRows returns the rows of the list in list order.
func (s *savedList) serverRows() []*serverRow {
	rows := make([]*serverRow, len(s.rows))
	for i, r := range s.rows {
		rows[i] = r.serverRow
	}
	return rows
}

func (s *savedList) newRow(e settings.ServerEntry) *savedRow {
	r := &savedRow{serverRow: newServerRow(e)}
	r.row.SetActivatable(true)
	r.row.ConnectActivated(s.withRow(r, (*savedList).activated))

	handle := gtk.NewImageFromIconName("list-drag-handle-symbolic")
	handle.AddCSSClass("drag-handle")
	handle.SetTooltipText(i18n.Tr("Drag to reorder"))
	handle.SetCursorFromName("grab")
	r.row.AddPrefix(handle)
	s.dragSource(r, handle)
	keepClicks(handle)
	s.dropTarget(r)

	r.active = gtk.NewImageFromIconName("object-select-symbolic")
	r.active.SetTooltipText(i18n.Tr("Connected"))
	r.active.SetVisible(false)
	r.marks.Append(r.active)
	r.setNarrow(s.narrow)

	// Assistive technology runs a row's first action as its default action
	// and gets only the actions of the row's own group: that group holds
	// Connect alone, which also stays the menu's first entry.
	rowActions := gio.NewSimpleActionGroup()
	connect := gio.NewSimpleAction("connect", nil)
	connectRow := s.withRow(r, (*savedList).connect)
	connect.ConnectActivate(func(*glib.Variant) { connectRow() })
	rowActions.AddAction(connect)
	r.row.InsertActionGroup("row", rowActions)

	r.actions = gio.NewSimpleActionGroup()
	r.move = gio.NewSimpleAction("move", nil)
	move := s.withRow(r, (*savedList).moveSoon)
	r.move.ConnectActivate(func(*glib.Variant) { move() })
	forget := gio.NewSimpleAction("forget", nil)
	forgetRow := s.withRow(r, (*savedList).forget)
	forget.ConnectActivate(func(*glib.Variant) { forgetRow() })
	edit := gio.NewSimpleAction("edit", nil)
	editRow := s.withRow(r, func(s *savedList, r *savedRow) { s.edit(r.entry) })
	edit.ConnectActivate(func(*glib.Variant) { editRow() })
	r.actions.AddAction(edit)
	r.actions.AddAction(r.move)
	r.actions.AddAction(forget)

	r.menu = gio.NewMenu()
	first := gio.NewMenu()
	first.Append(i18n.Tr("Connect"), "row.connect")
	first.Append(i18n.Tr("Edit…"), "saved.edit")
	first.Append(i18n.Tr("Move…"), "saved.move")
	r.menu.AppendSection("", first)
	remove := gio.NewMenu()
	remove.Append(i18n.Tr("Forget Connection"), "saved.forget")
	r.menu.AppendSection("", remove)
	r.more = gtk.NewMenuButton()
	r.more.SetIconName("view-more-symbolic")
	r.more.AddCSSClass("flat")
	r.more.SetVAlign(gtk.AlignCenter)
	r.more.SetTooltipText(i18n.Tr("More"))
	r.more.SetPopover(&r.newMenu().Popover)
	r.row.AddSuffix(r.more)
	r.badge = gtk.NewImageFromIconName("mail-forward-symbolic")
	r.badge.AddCSSClass("move-badge")
	r.badge.SetTooltipText(i18n.Tr("Being moved"))
	r.badge.SetVisible(false)
	r.row.AddSuffix(r.badge)
	s.contextMenu(r, handle)
	return r
}

// newMenu builds the menu of r, for its More button or a right click.
func (r *savedRow) newMenu() *gtk.PopoverMenu {
	pm := gtk.NewPopoverMenuFromModel(r.menu)
	pm.InsertActionGroup("saved", r.actions)
	return pm
}

// contextMenu opens the menu of r with a right click or a long press
// where it is, and with the Menu key or Shift+F10, pointing at the row. A
// long press on handle only drags the row. A menu ends moving a row.
func (s *savedList) contextMenu(r *savedRow, handle *gtk.Image) {
	ws, wr := s.self, weak.Make(r)
	popup := func(at func(r *savedRow) gdk.Rectangle) bool {
		s, r := ws.Value(), wr.Value()
		if s == nil || r == nil {
			return false
		}
		s.cancelMove(false)
		rowmenu.PopupAt(r.row, r.newMenu(), at(r))
		return true
	}
	rowmenu.Attach(r.row, func(x, y float64) {
		popup(func(*savedRow) gdk.Rectangle { return gdk.NewRectangle(int(x), int(y), 1, 1) })
	}, handle)
	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		return rowmenu.IsMenuKey(keyval, state) && popup(func(r *savedRow) gdk.Rectangle {
			return gdk.NewRectangle(0, 0, r.row.Width(), r.row.Height())
		})
	})
	r.row.AddController(keys)
}

// dragSource lets the handle drag its row.
func (s *savedList) dragSource(r *savedRow, handle *gtk.Image) {
	src := gtk.NewDragSource()
	src.SetActions(gdk.ActionMove)
	var hotX, hotY float64
	var icon *dragicon.Icon
	ws, wr, handleRef := s.self, weak.Make(r), weakref.New(handle)
	src.ConnectPrepare(func(x, y float64) *gdk.ContentProvider {
		s, r := ws.Value(), wr.Value()
		handle, ok := handleRef.Get()
		if s == nil || r == nil || !ok {
			return nil
		}
		hotX, hotY = x, y
		if p, ok := handle.ComputePoint(r.row, graphene.NewPointAlloc().Init(float32(x), float32(y))); ok {
			hotX, hotY = float64(p.X()), float64(p.Y())
		}
		s.cancelMove(false)
		s.dragging = r
		return gdk.NewContentProviderForValue(coreglib.NewValue(r.entry.Name))
	})
	src.ConnectDragBegin(func(drag gdk.Dragger) {
		r := wr.Value()
		if r == nil {
			return
		}
		// The icon is a copy of the row in a card of the row's width, as
		// GNOME Settings does; the row itself stays in place, dimmed.
		copyList := gtk.NewListBox()
		copyList.AddCSSClass("boxed-list")
		copyList.SetSizeRequest(r.row.Width(), r.row.Height())
		copyRow := adw.NewActionRow()
		copyRow.SetUseMarkup(false)
		copyRow.SetTitle(r.row.Title())
		copyRow.SetTitleLines(2)
		copyRow.SetSubtitle(r.row.Subtitle())
		copyRow.SetSubtitleLines(2)
		copyRow.AddPrefix(gtk.NewImageFromIconName("list-drag-handle-symbolic"))
		copyList.Append(copyRow)
		icon = dragicon.Set(drag, copyList)
		gdk.BaseDrag(drag).SetHotspot(int(hotX), int(hotY))
		r.row.AddCSSClass("dragged")
	})
	end := s.withRow(r, func(s *savedList, r *savedRow) {
		r.row.RemoveCSSClass("dragged")
		s.dragging = nil
		s.speed = 0
	})
	src.ConnectDragEnd(func(gdk.Dragger, bool) {
		icon.End()
		icon = nil
		end()
	})
	handle.AddController(src)
}

// dropTarget makes r accept a dragged row: dropped on its upper half the
// dragged row goes above r, on its lower half below it. A line shows where.
func (s *savedList) dropTarget(r *savedRow) {
	target := gtk.NewDropTarget(coreglib.TypeString, gdk.ActionMove)
	ws, wr := s.self, weak.Make(r)
	mark := func(y float64) gdk.DragAction {
		s, r := ws.Value(), wr.Value()
		if s == nil || r == nil {
			return 0
		}
		r.row.RemoveCSSClass("drop-above")
		r.row.RemoveCSSClass("drop-below")
		if s.dragging == nil || s.dragging == r {
			return 0
		}
		if y < float64(r.row.Height())/2 {
			r.row.AddCSSClass("drop-above")
		} else {
			r.row.AddCSSClass("drop-below")
		}
		return gdk.ActionMove
	}
	target.ConnectEnter(func(_, y float64) gdk.DragAction { return mark(y) })
	target.ConnectMotion(func(_, y float64) gdk.DragAction { return mark(y) })
	target.ConnectLeave(func() {
		if r := wr.Value(); r != nil {
			r.row.RemoveCSSClass("drop-above")
			r.row.RemoveCSSClass("drop-below")
		}
	})
	target.ConnectDrop(func(_ *coreglib.Value, _, y float64) bool {
		s, r := ws.Value(), wr.Value()
		if s == nil || r == nil {
			return false
		}
		r.row.RemoveCSSClass("drop-above")
		r.row.RemoveCSSClass("drop-below")
		src := s.dragging
		if src == nil || src == r {
			return false
		}
		from, pos := s.index(src), s.index(r)
		if y >= float64(r.row.Height())/2 {
			pos++ // below r
		}
		if from < pos {
			pos-- // the dragged row no longer counts above pos
		}
		s.place(src, pos)
		s.store(src, from)
		return true
	})
	r.row.AddController(target)
}

// autoScroll scrolls the list while a row is dragged near its top or
// bottom edge, faster the closer it gets.
func (s *savedList) autoScroll(y float64) {
	if s.dragging == nil {
		s.speed = 0
		return
	}
	h := float64(s.scroll.Height())
	switch {
	case y < savedAutoScrollEdgePx:
		s.speed = -savedAutoScrollStepPx * (1 - y/savedAutoScrollEdgePx)
	case y > h-savedAutoScrollEdgePx:
		s.speed = savedAutoScrollStepPx * (1 - (h-y)/savedAutoScrollEdgePx)
	default:
		s.speed = 0
	}
	if s.speed == 0 || s.ticking {
		return
	}
	s.ticking = true
	ws := s.self
	s.scroll.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		s := ws.Value()
		if s == nil {
			return false
		}
		if s.speed == 0 || s.dragging == nil {
			s.ticking = false
			return false
		}
		adj := s.scroll.VAdjustment()
		adj.SetValue(min(max(adj.Value()+s.speed, adj.Lower()), adj.Upper()-adj.PageSize()))
		return true
	})
}

func (s *savedList) index(r *savedRow) int {
	for i, x := range s.rows {
		if x == r {
			return i
		}
	}
	return -1
}

// place puts r at index to in the list. The rows it passes are the ones
// taken out and put in again, so that r keeps the focus.
func (s *savedList) place(r *savedRow, to int) {
	from := s.index(r)
	if from < 0 || to < 0 || to >= len(s.rows) {
		return
	}
	for i := from; i < to; i++ {
		s.list.Remove(s.rows[i+1].row)
		s.list.Insert(s.rows[i+1].row, i)
		s.rows = moveRows(s.rows, i+1, i)
	}
	for i := from; i > to; i-- {
		s.list.Remove(s.rows[i-1].row)
		s.list.Insert(s.rows[i-1].row, i)
		s.rows = moveRows(s.rows, i-1, i)
	}
}

// store keeps the place of r, which was at index from before.
func (s *savedList) store(r *savedRow, from int) {
	at := s.index(r)
	if at < 0 || at == from {
		return
	}
	// The setting may hold entries the dialog does not show yet (saved
	// meanwhile); move relative to the row whose place r took.
	other := s.rows[max(at-1, 0)].entry
	if at < from {
		other = s.rows[at+1].entry
	}
	stored := s.c.settings.Servers()
	i := serverIndex(stored, r.entry.Host, r.entry.Port, r.entry.Username)
	j := serverIndex(stored, other.Host, other.Port, other.Username)
	if i >= 0 && j >= 0 {
		s.c.setServers(moveServer(stored, i, j))
	}
}

func moveRows(rows []*savedRow, from, to int) []*savedRow {
	r := rows[from]
	out := append(rows[:from:from], rows[from+1:]...)
	out = append(out[:to:to], append([]*savedRow{r}, out[to:]...)...)
	return out
}

// forget takes the connection out of the list. Its toast offers Undo; the
// password and avatar go when the toast goes, the dialog closes or Murmel
// ends (Controller.forgetLater).
func (s *savedList) forget(r *savedRow) {
	s.cancelMove(false)
	at := s.index(r)
	f := s.c.forgetLater(r.entry)
	s.drop(r)
	report := s.reporter()
	if !s.hasToasts {
		s.c.finishForgetting(f, report)
		return
	}
	s.pending = append(s.pending, f)
	toast := adw.NewToast(i18n.Tr("Connection forgotten"))
	toast.SetButtonLabel(i18n.Tr("Undo"))
	c, ws := s.c, s.self
	toast.ConnectButtonClicked(func() {
		if c.undoForget(f) {
			if s := ws.Value(); s != nil {
				s.insert(f.entry, at)
			}
		}
	})
	toast.ConnectDismissed(func() { c.finishForgetting(f, report) })
	s.toasts.Do(func(o *adw.ToastOverlay) { o.AddToast(toast) })
}

// drop removes r from the list.
func (s *savedList) drop(r *savedRow) {
	s.cancelMove(false)
	if i := s.index(r); i >= 0 {
		s.rows = append(s.rows[:i:i], s.rows[i+1:]...)
	}
	s.list.Remove(r.row)
	if len(s.rows) == 0 {
		s.group.SetVisible(false)
	}
	s.updateActions()
}

// insert shows the saved connection e at index at again (Undo).
func (s *savedList) insert(e settings.ServerEntry, at int) {
	s.cancelMove(false)
	r := s.newRow(e)
	at = min(max(at, 0), len(s.rows))
	s.rows = slices.Insert(s.rows, at, r)
	s.list.Insert(r.row, at)
	s.updateActions()
	s.group.SetVisible(true)
	s.pings.ping(r.serverRow)
}

// finishPending ends the Undo time of the rows forgotten in this dialog.
func (s *savedList) finishPending() {
	s.closed = true
	s.cancelMove(false)
	report := s.reporter()
	for _, f := range s.pending {
		s.c.finishForgetting(f, report)
	}
	s.pending = nil
}

// reporter shows a problem's text as a toast in the dialog while it is
// open, then in the window; it may run on any goroutine.
func (s *savedList) reporter() func(text string, retry func()) {
	toasts, ws, b := s.toasts, s.self, s.c.appBus
	return func(text string, retry func()) {
		glib.IdleAdd(func() bool {
			if s := ws.Value(); s != nil && s.hasToasts && !s.closed {
				toast := adw.NewToast(text)
				ui.OfferRetry(toast, retry)
				toasts.Do(func(o *adw.ToastOverlay) { o.AddToast(toast) })
			} else {
				b.Emit(bus.PasswordProblem{Text: text, Retry: retry})
			}
			return false
		})
	}
}

// activated is a click on r, or Enter: it connects, but not while r is
// being moved.
func (s *savedList) activated(r *savedRow) {
	if s.moving != nil {
		return
	}
	s.connect(r)
}

// connect closes the dialog and connects to r's saved connection.
func (s *savedList) connect(r *savedRow) {
	e, c := r.entry, s.c
	s.dialog.Do(func(d *adw.Dialog) { d.Close() })
	c.connectSaved(e)
}

// updateActions turns "Move…" off while there is nothing to move past.
func (s *savedList) updateActions() {
	for _, r := range s.rows {
		r.move.SetEnabled(len(s.rows) > 1)
	}
}
