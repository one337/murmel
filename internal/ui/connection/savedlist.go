package connection

import (
	"context"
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

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/dragicon"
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

// savedList is the "Saved Connections" group of the connect dialog. Its
// order is the user's: rows are dragged by their handle or moved with the
// row menu, and every change is stored right away. It lives as long as the
// dialog (weakref.Owned); the closures of its widgets reach it and its rows
// through weak pointers.
type savedList struct {
	self  weak.Pointer[savedList]
	c     *Controller
	fill  func(settings.ServerEntry)
	group *adw.PreferencesGroup
	list  *gtk.ListBox
	rows  []*savedRow // in list order, mirrors the setting

	// editing is the account of the row being edited (hasEditing false:
	// none); forgotEditing runs when that row is forgotten.
	editing       secrets.Key
	hasEditing    bool
	forgotEditing func()

	pingCtx context.Context // while the list is on screen, nil otherwise

	toasts    weakref.Ref[*adw.ToastOverlay] // the dialog's
	hasToasts bool
	dialog    weakref.Ref[*adw.Dialog]
	// pending is the rows forgotten while the dialog is open whose Undo
	// toast may still be up; closing the dialog finishes them.
	pending []*forgotten

	dragging *savedRow // the row being dragged, nil otherwise
	scroll   *gtk.ScrolledWindow
	speed    float64 // auto-scroll per frame while dragging near an edge
	ticking  bool
}

// savedRow is a row of the list: a serverRow with a handle to drag it, a
// menu and a mark on the account connected right now.
type savedRow struct {
	*serverRow
	up     *gio.SimpleAction
	down   *gio.SimpleAction
	active *gtk.Image // shown on the account connected right now
}

// savedServersGroup lists the saved connections of dialog; the group is
// hidden while there are none. Activating a row calls fill.
func (c *Controller) savedServersGroup(dialog *adw.Dialog, fill func(settings.ServerEntry)) *savedList {
	servers := c.settings.Servers()
	s := &savedList{c: c, fill: fill}
	s.self = weakref.Owned(dialog, s)
	s.dialog = weakref.New(dialog)
	dialog.ConnectClosed(s.with((*savedList).finishPending))
	s.group = adw.NewPreferencesGroup()
	s.group.SetTitle(i18n.Tr("Saved Connections"))
	s.list = gtk.NewListBox()
	s.list.AddCSSClass("boxed-list")
	s.list.SetSelectionMode(gtk.SelectionNone)
	s.scroll = gtk.NewScrolledWindow()
	s.scroll.SetChild(s.list)
	s.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	s.scroll.SetPropagateNaturalHeight(true)
	s.scroll.SetMaxContentHeight(savedListMaxHeightPx)
	s.scroll.SetMinContentHeight(int(min(float64(len(servers)), savedListMinRows) * savedRowPx))
	s.scroll.AddCSSClass("saved-connections")
	s.scroll.SetOverflow(gtk.OverflowHidden) // clip rows to the rounded card
	// A permanent scrollbar and a fade over the last visible row show that
	// the list continues.
	s.scroll.SetOverlayScrolling(false)
	fade := gtk.NewBox(gtk.OrientationVertical, 0)
	fade.AddCSSClass("saved-connections-fade")
	fade.SetVAlign(gtk.AlignEnd)
	fade.SetCanTarget(false)
	adj := s.scroll.VAdjustment()
	adjRef, fadeRef := weakref.New(adj), weakref.New(fade)
	updateFade := func() {
		adj, ok1 := adjRef.Get()
		fade, ok2 := fadeRef.Get()
		if ok1 && ok2 {
			fade.SetVisible(adj.Value()+adj.PageSize() < adj.Upper()-1)
		}
	}
	adj.ConnectValueChanged(updateFade)
	adj.ConnectChanged(updateFade)
	overlay := gtk.NewOverlay()
	overlay.SetChild(s.scroll)
	overlay.AddOverlay(fade)
	s.group.Add(overlay)

	// A dragged row near the top or bottom edge scrolls the list.
	motion := gtk.NewDropControllerMotion()
	ws := s.self
	motion.ConnectMotion(func(_, y float64) {
		if s := ws.Value(); s != nil {
			s.autoScroll(y)
		}
	})
	motion.ConnectLeave(s.with(func(s *savedList) { s.speed = 0 }))
	s.scroll.AddController(motion)

	for _, e := range servers {
		r := s.newRow(e)
		s.rows = append(s.rows, r)
		s.list.Append(r.row)
	}
	s.updateActions()
	s.group.SetVisible(len(s.rows) > 0)

	// Ping while the list is on screen.
	var stop context.CancelFunc
	s.group.ConnectMap(s.with(func(s *savedList) {
		var ctx context.Context
		ctx, stop = context.WithCancel(context.Background()) //nolint:gosec // stop runs on unmap
		s.pingCtx = ctx
		go pingLoop(ctx, s.c.pingSlots(), s.serverRows)
	}))
	s.group.ConnectUnmap(s.with(func(s *savedList) {
		s.pingCtx = nil
		if stop != nil {
			stop()
		}
	}))
	return s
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

// setEditing marks the row of the account k as the one being edited (ok
// false: none): highlighted, and screen readers hear that it is being
// edited. Its suffixes stay as in every other row.
func (s *savedList) setEditing(k secrets.Key, ok bool) {
	s.editing, s.hasEditing = k, ok
	for _, r := range s.rows {
		if ok && sameAccount(r.entry, k.Host, k.Port, k.Username) {
			r.row.AddCSSClass("editing")
			// The row describes itself by a relation, which would
			// hide the description.
			r.row.ResetRelation(gtk.AccessibleRelationDescribedBy)
			r.row.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription},
				[]coreglib.Value{*coreglib.NewValue(i18n.Tr("Being edited"))})
		} else {
			r.row.RemoveCSSClass("editing")
			r.row.ResetProperty(gtk.AccessiblePropertyDescription)
		}
	}
}

// replace shows e in the row of the account old; a changed address is
// pinged anew.
func (s *savedList) replace(old secrets.Key, e settings.ServerEntry) {
	r := s.rowFor(old)
	if r == nil {
		return
	}
	moved := !strings.EqualFold(r.entry.Host, e.Host) || r.entry.Port != e.Port
	r.entry = e
	title, subtitle := rowTitles(e)
	r.row.SetTitle(title)
	r.row.SetSubtitle(subtitle)
	if moved {
		r.version.Store(0)
		r.checking()
		if s.pingCtx != nil {
			go pingRow(s.pingCtx, s.c.pingSlots(), r.serverRow)
		}
	}
}

// add appends a row for e and pings its server.
func (s *savedList) add(e settings.ServerEntry) {
	r := s.newRow(e)
	s.rows = append(s.rows, r)
	s.list.Append(r.row)
	s.updateActions()
	s.group.SetVisible(true)
	if s.pingCtx != nil {
		go pingRow(s.pingCtx, s.c.pingSlots(), r.serverRow)
	}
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
	r.row.ConnectActivated(s.withRow(r, func(s *savedList, r *savedRow) { s.fill(r.entry) }))

	handle := gtk.NewImageFromIconName("list-drag-handle-symbolic")
	handle.AddCSSClass("drag-handle")
	handle.SetTooltipText(i18n.Tr("Drag to reorder"))
	handle.SetCursorFromName("grab")
	r.row.AddPrefix(handle)
	s.dragSource(r, handle)
	s.dropTarget(r)

	r.active = gtk.NewImageFromIconName("object-select-symbolic")
	r.active.SetTooltipText(i18n.Tr("Connected"))
	r.active.SetVisible(false)
	r.row.AddSuffix(r.active)

	// Assistive technology runs a row's first action as its default action
	// and gets only the actions of the row's own group: that group holds
	// Connect alone, which also stays the menu's first entry.
	rowActions := gio.NewSimpleActionGroup()
	connect := gio.NewSimpleAction("connect", nil)
	connectRow := s.withRow(r, (*savedList).connect)
	connect.ConnectActivate(func(*glib.Variant) { connectRow() })
	rowActions.AddAction(connect)
	r.row.InsertActionGroup("row", rowActions)

	actions := gio.NewSimpleActionGroup()
	r.up = gio.NewSimpleAction("up", nil)
	up := s.withRow(r, func(s *savedList, r *savedRow) { s.move(r, s.index(r)-1) })
	r.up.ConnectActivate(func(*glib.Variant) { up() })
	r.down = gio.NewSimpleAction("down", nil)
	down := s.withRow(r, func(s *savedList, r *savedRow) { s.move(r, s.index(r)+1) })
	r.down.ConnectActivate(func(*glib.Variant) { down() })
	forget := gio.NewSimpleAction("forget", nil)
	forgetRow := s.withRow(r, (*savedList).forget)
	forget.ConnectActivate(func(*glib.Variant) { forgetRow() })
	actions.AddAction(r.up)
	actions.AddAction(r.down)
	actions.AddAction(forget)

	menu := gio.NewMenu()
	first := gio.NewMenu()
	first.Append(i18n.Tr("Connect"), "row.connect")
	menu.AppendSection("", first)
	order := gio.NewMenu()
	order.Append(i18n.Tr("Move Up"), "saved.up")
	order.Append(i18n.Tr("Move Down"), "saved.down")
	menu.AppendSection("", order)
	remove := gio.NewMenu()
	remove.Append(i18n.Tr("Forget Connection"), "saved.forget")
	menu.AppendSection("", remove)
	more := gtk.NewMenuButton()
	more.SetIconName("view-more-symbolic")
	more.AddCSSClass("flat")
	more.SetVAlign(gtk.AlignCenter)
	more.SetTooltipText(i18n.Tr("More"))
	popover := gtk.NewPopoverMenuFromModel(menu)
	popover.InsertActionGroup("saved", actions)
	more.SetPopover(&popover.Popover)
	r.row.AddSuffix(more)
	return r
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
		s.move(src, pos)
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

// move puts r at index to (in the list and the setting).
func (s *savedList) move(r *savedRow, to int) {
	from := s.index(r)
	if from < 0 || to < 0 || to >= len(s.rows) || from == to {
		return
	}
	stored := s.c.settings.Servers()
	if i := serverIndex(stored, r.entry.Host, r.entry.Port, r.entry.Username); i >= 0 {
		// The setting may hold entries the dialog does not show yet (saved
		// meanwhile); move relative to the shown target row.
		target := s.rows[to].entry
		if j := serverIndex(stored, target.Host, target.Port, target.Username); j >= 0 {
			s.c.setServers(moveServer(stored, i, j))
		}
	}
	s.rows = moveRows(s.rows, from, to)
	s.list.Remove(r.row)
	s.list.Insert(r.row, to)
	s.updateActions()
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

// drop removes r from the list and ends editing it.
func (s *savedList) drop(r *savedRow) {
	e := r.entry
	if i := s.index(r); i >= 0 {
		s.rows = append(s.rows[:i:i], s.rows[i+1:]...)
	}
	s.list.Remove(r.row)
	if len(s.rows) == 0 {
		s.group.SetVisible(false)
	}
	s.updateActions()
	if s.hasEditing && sameAccount(e, s.editing.Host, s.editing.Port, s.editing.Username) {
		s.setEditing(secrets.Key{}, false)
		if s.forgotEditing != nil {
			s.forgotEditing()
		}
	}
}

// insert shows the saved connection e at index at again (Undo).
func (s *savedList) insert(e settings.ServerEntry, at int) {
	r := s.newRow(e)
	at = min(max(at, 0), len(s.rows))
	s.rows = slices.Insert(s.rows, at, r)
	s.list.Insert(r.row, at)
	s.updateActions()
	s.group.SetVisible(true)
	if s.pingCtx != nil {
		go pingRow(s.pingCtx, s.c.pingSlots(), r.serverRow)
	}
}

// finishPending ends the Undo time of the rows forgotten in this dialog.
func (s *savedList) finishPending() {
	report := s.reporter()
	for _, f := range s.pending {
		s.c.finishForgetting(f, report)
	}
	s.pending = nil
}

// reporter shows a problem's text as a toast in the dialog while it is
// open; it may run on any goroutine.
func (s *savedList) reporter() func(string) {
	toasts, haveToasts := s.toasts, s.hasToasts
	return func(text string) {
		glib.IdleAdd(func() bool {
			if haveToasts {
				toasts.Do(func(o *adw.ToastOverlay) { o.AddToast(adw.NewToast(text)) })
			}
			return false
		})
	}
}

// connect closes the dialog and connects to r's saved connection.
func (s *savedList) connect(r *savedRow) {
	e, c := r.entry, s.c
	s.dialog.Do(func(d *adw.Dialog) { d.Close() })
	c.connectSaved(e)
}

// updateActions disables "Move Up" on the first row and "Move Down" on
// the last.
func (s *savedList) updateActions() {
	for i, r := range s.rows {
		r.up.SetEnabled(i > 0)
		r.down.SetEnabled(i < len(s.rows)-1)
	}
}
