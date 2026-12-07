package connection

import (
	"context"
	"log/slog"
	"net"
	"strconv"
	"weak"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/avatarpick"
	"github.com/one337/murmel/internal/ui/rowmenu"
	"github.com/one337/murmel/internal/ui/weakref"
)

// quickListWidthPx is the width the start page gives its quick
// connections at most.
const quickListWidthPx = 440

// quickHost is where the quick connections show: the start page.
type quickHost interface {
	QuickConnections() *ui.Slot
	SetQuickConnectionCount(n int)
}

// quickList is the start page's list of saved connections to connect to
// at once: the first ones of the Server Manager's list, as many as the
// setting asks for. A row connects when activated (a click, Enter) or
// with its Connect button; its menu (a right click, a long press, the
// Menu key or Shift+F10) edits the connection in the Server Manager. The
// list follows the saved connections and the setting, and pings its
// servers while it is on screen. Main loop only.
type quickList struct {
	c    *Controller
	host quickHost
	list *gtk.ListBox
	rows []*serverRow

	pingCtx context.Context // while the list is on screen, nil otherwise
}

// AttachQuickConnections puts the quick connections on the start page of
// host. Main loop only.
func (c *Controller) AttachQuickConnections(host quickHost) {
	q := &quickList{c: c, host: host, list: gtk.NewListBox()}
	q.list.AddCSSClass("boxed-list")
	q.list.SetSelectionMode(gtk.SelectionNone)
	wq := weak.Make(q)
	q.list.ConnectRowActivated(func(row *gtk.ListBoxRow) {
		if q := wq.Value(); q != nil {
			if r := q.rowOf(row); r != nil {
				q.c.connectSaved(r.entry)
			}
		}
	})
	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		q := wq.Value()
		return q != nil && q.onKey(keyval, state)
	})
	q.list.AddController(keys)

	var stop context.CancelFunc
	q.list.ConnectMap(func() {
		if q := wq.Value(); q != nil {
			var ctx context.Context
			ctx, stop = context.WithCancel(context.Background()) //nolint:gosec // stop runs on unmap
			q.pingCtx = ctx
			go pingLoop(ctx, q.c.pingSlots(), q.serverRows)
		}
	})
	q.list.ConnectUnmap(func() {
		if q := wq.Value(); q != nil {
			q.pingCtx = nil
		}
		if stop != nil {
			stop()
		}
	})

	clamp := adw.NewClamp()
	clamp.SetMaximumSize(quickListWidthPx)
	clamp.SetChild(q.list)
	host.QuickConnections().Set(clamp)
	c.quick = q
	q.rebuild()
}

// setServers stores the saved connections and shows them on the start
// page.
func (c *Controller) setServers(list []settings.ServerEntry) {
	c.settings.SetServers(list)
	if c.quick != nil {
		c.quick.rebuild()
	}
}

// shown is the saved connections the setting puts on the start page.
func quickEntries(servers []settings.ServerEntry, n int) []settings.ServerEntry {
	if n == settings.StartPageAll || n >= len(servers) {
		return servers
	}
	return servers[:max(n, 0)]
}

// rebuild shows the saved connections anew.
func (q *quickList) rebuild() {
	for _, r := range q.rows {
		q.list.Remove(r.row)
	}
	q.rows = nil
	for _, e := range quickEntries(q.c.settings.Servers(), q.c.settings.StartPageConnections()) {
		r := q.newRow(e)
		q.rows = append(q.rows, r)
		q.list.Append(r.row)
		if q.pingCtx != nil {
			go pingRow(q.pingCtx, q.c.pingSlots(), r)
		}
	}
	q.host.SetQuickConnectionCount(len(q.rows))
}

func (q *quickList) serverRows() []*serverRow { return append([]*serverRow(nil), q.rows...) }

func (q *quickList) newRow(e settings.ServerEntry) *serverRow {
	r := newServerRow(e)
	r.row.SetActivatable(true)
	c := q.c
	// One stop for the Tab key per row: the row connects when activated,
	// the button is there for the pointer.
	connect := gtk.NewButtonWithLabel(i18n.Tr("Connect"))
	connect.SetVAlign(gtk.AlignCenter)
	connect.SetCanFocus(false)
	connect.ConnectClicked(func() { c.connectSaved(e) })
	r.row.AddSuffix(connect)

	wq, wr := weak.Make(q), weak.Make(r)
	rowmenu.Attach(r.row, func(x, y float64) {
		if q, r := wq.Value(), wr.Value(); q != nil && r != nil {
			q.menu(r, gdk.NewRectangle(int(x), int(y), 1, 1))
		}
	})
	return r
}

// rowOf returns the quick connection shown by row, or nil.
func (q *quickList) rowOf(row gtk.Widgetter) *serverRow {
	for _, r := range q.rows {
		if coreglib.BaseObject(r.row).Native() == coreglib.BaseObject(row).Native() {
			return r
		}
	}
	return nil
}

// onKey opens the menu of the focused row with the Menu key or Shift+F10.
func (q *quickList) onKey(keyval uint, state gdk.ModifierType) bool {
	return rowmenu.IsMenuKey(keyval, state) && q.menuForFocused()
}

// menuForFocused opens the menu of the row with the keyboard focus,
// pointing at the whole row; false when no row has it.
func (q *quickList) menuForFocused() bool {
	focus := q.list.FocusChild()
	if focus == nil {
		return false
	}
	r := q.rowOf(focus)
	if r == nil {
		return false
	}
	q.menu(r, gdk.NewRectangle(0, 0, r.row.Width(), r.row.Height()))
	return true
}

// menu opens the menu of r pointing at the area at of its row.
func (q *quickList) menu(r *serverRow, at gdk.Rectangle) {
	e, c := r.entry, q.c
	model := gio.NewMenu()
	model.Append(i18n.Tr("Edit…"), "quick.edit")
	edit := gio.NewSimpleAction("edit", nil)
	edit.ConnectActivate(func(*glib.Variant) { c.editSaved(e) })
	actions := gio.NewSimpleActionGroup()
	actions.AddAction(edit)
	pm := gtk.NewPopoverMenuFromModel(model)
	pm.InsertActionGroup("quick", actions)
	self := weakref.New(pm)
	pm.ConnectClosed(func() {
		// After the chosen action ran; the menu is made anew next time.
		glib.IdleAdd(func() bool {
			self.Do(func(pm *gtk.PopoverMenu) { pm.Unparent() })
			return false
		})
	})
	rowmenu.PopupAt(r.row, pm, at)
}

// editSaved opens the Server Manager editing the saved connection e and
// returns its form.
func (c *Controller) editSaved(e settings.ServerEntry) *connectForm {
	dialog, form, saved := c.newConnectDialog(ui.ConnectRequest{})
	saved.fill(e)
	dialog.Present(c.win)
	return form
}

// connectSaved connects to the saved connection e as saved: its password
// from where passwords are kept, its certificate and avatar. Without a
// password the server's answer asks for one, as for any connection. A
// certificate that cannot be loaded opens the Server Manager on e
// instead, which says so.
func (c *Controller) connectSaved(e settings.ServerEntry) {
	var identity *certs.Identity
	if e.IdentityID != "" {
		id, err := c.certs.Load(e.IdentityID)
		if err != nil {
			slog.Warn("connect: certificate not loaded", "id", e.IdentityID, "err", err)
			c.editSaved(e).identityNote(i18n.Tr("This certificate could not be loaded."))
			return
		}
		identity = id
	}
	avatars := c.avatarStore()
	texture := avatars.Load(avatarpick.AccountKey(e.Host, e.Port, e.Username))
	if texture == nil {
		texture = avatars.Load(avatarpick.DefaultKey)
	}
	key := accountOf(e)
	go func() {
		pw, err := c.passwords.Lookup(key)
		if err != nil {
			slog.Info("keyring lookup failed", "err", err)
			pw = ""
		}
		glib.IdleAdd(func() bool {
			c.startDial(&dialParams{
				addr:     net.JoinHostPort(e.Host, strconv.Itoa(e.Port)),
				username: e.Username,
				password: pw,
				identity: identity,
				texture:  texture,
			})
			return false
		})
	}()
}
