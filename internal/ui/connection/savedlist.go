package connection

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync/atomic"
	"time"
	"weak"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/avatarpick"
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

	toasts    weakref.Ref[*adw.ToastOverlay] // the dialog's
	hasToasts bool

	dragging *savedRow // the row being dragged, nil otherwise
	scroll   *gtk.ScrolledWindow
	speed    float64 // auto-scroll per frame while dragging near an edge
	ticking  bool
}

type savedRow struct {
	entry  settings.ServerEntry
	row    *adw.ActionRow
	up     *gio.SimpleAction
	down   *gio.SimpleAction
	users  *gtk.Label // "5/100" from the server's ping answer
	active *gtk.Image // shown on the account connected right now
	dot    *gtk.Box   // green: answers, red: no answer, grey: checking
	status *gtk.Box
	// version is the server version the last ping answer reported (0
	// before one): the next ping takes that version's format.
	version atomic.Uint64
}

// Servers are pinged (Mumble's UDP ping, which also reports the user
// count) while the dialog shows the list.
const (
	savedPingEvery    = 15 * time.Second
	savedPingTimeout  = 2 * time.Second
	savedPingInterval = 500 * time.Millisecond // resend within the timeout
)

// savedServersGroup lists the saved connections of dialog (nil when there
// are none). Activating a row calls fill.
func (c *Controller) savedServersGroup(dialog *adw.Dialog, fill func(settings.ServerEntry)) *savedList {
	servers := c.settings.Servers()
	if len(servers) == 0 {
		return nil
	}
	s := &savedList{c: c, fill: fill}
	s.self = weakref.Owned(dialog, s)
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

	// Ping while the list is on screen.
	var stop context.CancelFunc
	s.group.ConnectMap(s.with(func(s *savedList) {
		var ctx context.Context
		ctx, stop = context.WithCancel(context.Background()) //nolint:gosec // stop runs on unmap
		go s.pingLoop(ctx)
	}))
	s.group.ConnectUnmap(func() {
		if stop != nil {
			stop()
		}
	})
	return s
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

// pingLoop pings every listed server now and then every savedPingEvery
// until ctx ends.
func (s *savedList) pingLoop(ctx context.Context) {
	for {
		rows := make(chan []*savedRow, 1)
		glib.IdleAdd(func() bool {
			rows <- append([]*savedRow(nil), s.rows...)
			return false
		})
		var list []*savedRow
		select {
		case list = <-rows:
		case <-ctx.Done():
			return
		}
		for _, r := range list {
			go s.pingRow(ctx, r)
		}
		select {
		case <-time.After(savedPingEvery):
		case <-ctx.Done():
			return
		}
	}
}

// pingRow pings the server of r and shows the answer while ctx lasts; the
// ping ends with ctx, so a closed dialog does not wait for its timeout.
func (s *savedList) pingRow(ctx context.Context, r *savedRow) {
	resp, err := r.ping(ctx)
	glib.IdleAdd(func() bool {
		if ctx.Err() == nil {
			r.showPing(resp, err)
		}
		return false
	})
}

// ping pings the server of r in the format of the version its last answer
// reported, and keeps the version of this answer.
func (r *savedRow) ping(ctx context.Context) (*gumble.PingResponse, error) {
	addr := net.JoinHostPort(r.entry.Host, strconv.Itoa(r.entry.Port))
	resp, err := gumble.PingVersion(ctx, addr, r.version.Load(), savedPingInterval, savedPingTimeout)
	if err == nil {
		r.version.Store(resp.Version.Full())
	}
	return resp, err
}

// showPing shows a ping answer: users and round trip, or that the server
// did not answer.
func (r *savedRow) showPing(resp *gumble.PingResponse, err error) {
	r.dot.RemoveCSSClass("checking")
	if err != nil || resp == nil {
		r.dot.RemoveCSSClass("connected")
		r.dot.AddCSSClass("disconnected")
		r.users.SetVisible(false)
		r.status.SetTooltipText(i18n.Tr("The server did not answer. It may be offline, or it does not answer pings."))
		return
	}
	r.dot.RemoveCSSClass("disconnected")
	r.dot.AddCSSClass("connected")
	ms := max(int(resp.Ping.Round(time.Millisecond)/time.Millisecond), 1)
	r.users.SetVisible(true)
	r.users.SetText(fmt.Sprintf("%d/%d", resp.ConnectedUsers, resp.MaximumUsers))
	major, minor, _ := resp.Version.SemanticVersion()
	r.status.SetTooltipText(fmt.Sprintf(i18n.Tr("Mumble %d.%d · %d of %d users · %d ms"),
		major, minor, resp.ConnectedUsers, resp.MaximumUsers, ms))
}

func (s *savedList) newRow(e settings.ServerEntry) *savedRow {
	r := &savedRow{entry: e, row: adw.NewActionRow()}
	r.row.SetUseMarkup(false) // the name and host are the user's text
	r.row.SetTitle(e.Name)
	r.row.SetTitleLines(1)
	r.row.SetSubtitle(net.JoinHostPort(e.Host, strconv.Itoa(e.Port)))
	r.row.SetActivatable(true)
	r.row.ConnectActivated(s.withRow(r, func(s *savedList, r *savedRow) { s.fill(r.entry) }))

	handle := gtk.NewImageFromIconName("list-drag-handle-symbolic")
	handle.AddCSSClass("drag-handle")
	handle.SetTooltipText(i18n.Tr("Drag to reorder"))
	handle.SetCursorFromName("grab")
	r.row.AddPrefix(handle)
	s.dragSource(r, handle)
	s.dropTarget(r)

	// Users online and a status dot like the connection dot of the main
	// window; ping and server version in the tooltip.
	r.users = gtk.NewLabel("")
	r.users.AddCSSClass("caption")
	r.users.AddCSSClass("numeric")
	r.users.AddCSSClass("dimmed")
	r.users.SetVisible(false)
	r.dot = gtk.NewBox(gtk.OrientationHorizontal, 0)
	r.dot.AddCSSClass("status-dot")
	r.dot.AddCSSClass("checking")
	r.dot.SetVAlign(gtk.AlignCenter)
	r.status = gtk.NewBox(gtk.OrientationHorizontal, 10)
	r.status.AddCSSClass("server-status")
	r.status.SetVAlign(gtk.AlignCenter)
	r.status.Append(r.users)
	r.status.Append(r.dot)
	r.status.SetTooltipText(i18n.Tr("Checking the server…"))
	r.row.AddSuffix(r.status)

	r.active = gtk.NewImageFromIconName("object-select-symbolic")
	r.active.SetTooltipText(i18n.Tr("Connected"))
	r.active.SetVisible(false)
	r.row.AddSuffix(r.active)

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
	r.row.InsertActionGroup("saved", actions)

	menu := gio.NewMenu()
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
	more.SetMenuModel(menu)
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
		copyRow.SetTitleLines(1)
		copyRow.SetSubtitle(r.row.Subtitle())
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
			s.c.settings.SetServers(moveServer(stored, i, j))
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

// forget removes the connection with its keyring password and avatar.
func (s *savedList) forget(r *savedRow) {
	e := r.entry
	s.c.settings.SetServers(removeServer(s.c.settings.Servers(), e.Host, e.Port, e.Username))
	if err := s.c.avatarStore().Save(avatarpick.AccountKey(e.Host, e.Port, e.Username), nil); err != nil {
		slog.Info("avatar not removed", "err", err)
	}
	if i := s.index(r); i >= 0 {
		s.rows = append(s.rows[:i:i], s.rows[i+1:]...)
	}
	s.list.Remove(r.row)
	if len(s.rows) == 0 {
		s.group.SetVisible(false)
	}
	s.updateActions()
	key := secrets.Key{Host: e.Host, Port: e.Port, Username: e.Username}
	toasts, haveToasts := s.toasts, s.hasToasts
	go func() {
		err := s.c.passwords.Delete(key)
		text := passwordProblem(err, true)
		if text == "" {
			return
		}
		slog.Info("keyring delete failed", "err", err)
		glib.IdleAdd(func() bool {
			if haveToasts {
				toasts.Do(func(o *adw.ToastOverlay) { o.AddToast(adw.NewToast(text)) })
			}
			return false
		})
	}()
}

// updateActions disables "Move Up" on the first row and "Move Down" on
// the last.
func (s *savedList) updateActions() {
	for i, r := range s.rows {
		r.up.SetEnabled(i > 0)
		r.down.SetEnabled(i < len(s.rows)-1)
	}
}
