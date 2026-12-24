package connection

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"weak"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/weakref"
)

// The Server Manager is as wide as its longest row titles need; its
// height follows its pages. The smallest size is a narrow window (GNOME's
// smallest, 360×294); below managerNarrowPx it uses its narrow layout.
const (
	managerWidthPx     = 440
	managerMinWidthPx  = 360
	managerMinHeightPx = 294
	managerNarrowPx    = 400
)

// The tags of the Server Manager's pages.
const (
	listPageTag = "list"
	formPageTag = "form"
)

// manager is the Server Manager: a page with the saved connections and one
// with the form for a new or saved connection. It opens on the form when
// nothing is saved yet or when it is about one connection (a link, or one
// edited from the start page). It lives as long as the dialog
// (weakref.Owned); the closures of its widgets reach it through a weak
// pointer. Main loop only.
type manager struct {
	c      *Controller
	self   weak.Pointer[manager]
	dialog weakref.Ref[*adw.Dialog]

	nav      *adw.NavigationView
	toasts   *adw.ToastOverlay
	list     *savedList
	form     *connectForm
	formPage *adw.NavigationPage
	formHead *adw.WindowTitle // the form's title in its header bar
	newRow   *adw.ButtonRow
	banners  []*adw.Banner

	// foot is the form's bottom bar: what the connection is saved as, over
	// the buttons. plain saves, or connects once (once); suggested connects,
	// and saves as well.
	savedAs   *gtk.Label
	buttons   *gtk.Box
	plain     *gtk.Button
	suggested *gtk.Button

	// single: the dialog is about one connection and closes once it is
	// saved. once: the form offers to connect without saving.
	single, once bool
	narrow       bool
	opened       int // counts what the form was opened for
}

func (c *Controller) showConnectDialog(req ui.ConnectRequest) {
	dialog, _ := c.newRequestManager(req)
	dialog.Present(c.win)
}

// newRequestManager builds the Server Manager for the "Connect…" button (an
// empty req) or a link. A link that names no username is about the account
// with the default one, or else about the only one saved for its server.
func (c *Controller) newRequestManager(req ui.ConnectRequest) (*adw.Dialog, *manager) {
	dialog, m := c.newManager(req)
	if req.Host != "" && req.Username == "" && !m.form.hasEditing {
		if e, ok := onlySaved(c.settings.Servers(), req.Host, m.form.reqPort); ok {
			m.openRequested(e)
			m.form.setFromLink(true)
		}
	}
	switch {
	case req.Host == "":
	case m.form.hasEditing:
		m.formHead.SetSubtitle(i18n.Tr("Saved Connection"))
	default:
		m.titleForm(i18n.Tr("Open Link"))
	}
	return dialog, m
}

// changeConnection opens the Server Manager to change the connection of p,
// which failed, as a saved or as a new one. The form holds what the user
// chose for it, and else what is saved. An attempt that was not to be saved
// leaves that choice open once more.
func (c *Controller) changeConnection(p *dialParams) {
	host, portStr, err := net.SplitHostPort(p.addr)
	if err != nil {
		host = p.addr
	}
	port, _ := strconv.Atoi(portStr)
	dialog, m := c.newManager(ui.ConnectRequest{Host: host, Port: port, Username: p.username, Password: p.password})
	f := m.form
	identityID := ""
	if p.identity != nil {
		identityID = p.identity.Meta.ID
	}
	f.selectSaved(identityID)
	if p.given != nil {
		f.bring(p.given.text, p.given.typed)
	}
	if p.avatarChosen {
		f.avatarRow.SetData(p.avatar)
		f.avatarChanged = true
	}
	if p.unsaved {
		m.once = true
		m.update()
	}
	dialog.Present(c.win)
}

// newConnectDialog builds the Server Manager for req and returns it with
// its form and its saved list, which live as long as the dialog.
func (c *Controller) newConnectDialog(req ui.ConnectRequest) (*adw.Dialog, *connectForm, *savedList) {
	dialog, m := c.newManager(req)
	return dialog, m.form, m.list
}

func (c *Controller) newManager(req ui.ConnectRequest) (*adw.Dialog, *manager) {
	dialog := adw.NewDialog()
	dialog.SetTitle(i18n.Tr("Server Manager"))
	dialog.SetContentWidth(managerWidthPx)
	// The size it can shrink to: the narrow layout (its breakpoint needs
	// one).
	dialog.SetSizeRequest(managerMinWidthPx, managerMinHeightPx)
	ctx, cancel := context.WithCancel(c.appCtx)
	dialog.ConnectClosed(cancel)

	m := &manager{c: c, dialog: weakref.New(dialog)}
	m.self = weakref.Owned(dialog, m)
	m.form = c.newConnectForm(dialog, ctx, req)
	m.form.changed = m.with((*manager).update)
	m.form.openPasswords = m.with(func(m *manager) { m.openPasswords() })
	m.form.resetChannels = m.with((*manager).resetChannels)
	m.list = c.savedServersGroup(dialog)
	edit := m.self
	m.list.edit = func(e settings.ServerEntry) {
		if m := edit.Value(); m != nil {
			m.openSaved(e)
			m.push()
		}
	}

	m.nav = adw.NewNavigationView()
	// As tall as the taller page from the start: the dialog does not grow
	// with its content later, and the form would be cut off.
	m.nav.SetVhomogeneous(true)
	listPage := m.newListPage()
	m.formPage = m.newFormPage()
	first, second := listPage, m.formPage
	if req.Host != "" || len(m.list.rows) == 0 {
		first, second = second, first
	}
	m.nav.Add(first) // the first page added is the one shown
	m.nav.Add(second)
	coreglib.BaseObject(m.nav).NotifyProperty("visible-page", m.with((*manager).setDefault))

	// Problems with what the dialog does show above its pages.
	m.toasts = adw.NewToastOverlay()
	m.toasts.SetChild(m.nav)
	m.list.toasts, m.list.hasToasts = weakref.New(m.toasts), true
	dialog.SetChild(m.toasts)

	narrow := adw.NewBreakpoint(adw.NewBreakpointConditionLength(
		adw.BreakpointConditionMaxWidth, managerNarrowPx, adw.LengthUnitPx))
	narrow.ConnectApply(m.with(func(m *manager) { m.setNarrow(true) }))
	narrow.ConnectUnapply(m.with(func(m *manager) { m.setNarrow(false) }))
	dialog.AddBreakpoint(narrow)

	// While connected, a banner on both pages says that connecting ends
	// that connection, and the saved list marks its account.
	m.showConnection()
	bus.SubscribeCtx(ctx, c.appBus, func(bus.Connected) { m.with((*manager).showConnection)() })
	bus.SubscribeCtx(ctx, c.appBus, func(bus.Disconnected) { m.with((*manager).showConnection)() })
	bus.SubscribeCtx(ctx, c.appBus, func(bus.ConnectError) { m.with((*manager).showConnection)() })
	bus.SubscribeCtx(ctx, c.appBus, func(bus.ConnectionInfo) { m.with((*manager).showConnection)() }) // the label

	// A request for a saved account edits that entry; only a password it
	// brought stands in the place of the saved one.
	m.titleForm(i18n.Tr("New Connection"))
	if req.Host != "" {
		m.single, m.once = true, true
		if e, ok := m.form.formEntry(); ok {
			if r := m.list.rowFor(accountOf(e)); r != nil {
				m.openRequested(r.entry)
			}
		}
	}
	m.update()
	m.setDefault()
	if first == m.formPage {
		dialog.SetFocus(m.form.host)
		wm := m.self
		narrowed := func() bool {
			m := wm.Value()
			return m != nil && m.narrow
		}
		dialog.ConnectMap(m.with(func(m *manager) { m.form.focusAddress(narrowed) }))
	} else {
		dialog.SetFocus(m.newRow)
	}
	return dialog, m
}

// with returns a callback that runs fn with the manager while it exists.
func (m *manager) with(fn func(m *manager)) func() {
	wm := m.self
	return func() {
		if m := wm.Value(); m != nil {
			fn(m)
		}
	}
}

func (m *manager) close() { m.dialog.Do(func(d *adw.Dialog) { d.Close() }) }

// newPage builds a page of the dialog with the banner about the
// connection above its groups.
func (m *manager) newPage(tag, title string, groups ...gtk.Widgetter) dialogPage {
	page := newDialogPage(title, groups...)
	page.SetTag(tag)
	banner := adw.NewBanner("")
	banner.SetUseMarkup(false) // label and host are the user's text
	m.banners = append(m.banners, banner)
	page.view.AddTopBar(banner)
	return page
}

func (m *manager) newListPage() *adw.NavigationPage {
	m.newRow = adw.NewButtonRow()
	m.newRow.SetTitle(i18n.Tr("New Connection"))
	m.newRow.SetStartIconName("list-add-symbolic")
	m.newRow.ConnectActivated(m.with(func(m *manager) {
		m.openNew()
		m.push()
	}))
	add := adw.NewPreferencesGroup()
	add.Add(m.newRow)
	page := m.newPage(listPageTag, i18n.Tr("Server Manager"), add, m.list.group)
	m.list.scrollWith(page.scroll)
	bar := m.list.newMoveBar()
	page.view.AddBottomBar(bar.Widget())
	m.list.moveWith(page.view, bar)
	return page.NavigationPage
}

func (m *manager) newFormPage() *adw.NavigationPage {
	f := m.form
	page := m.newPage(formPageTag, "", f.linkNote, f.who, f.conflictNote, f.nameNote, f.server, f.account)
	m.formHead = adw.NewWindowTitle("", "")
	page.header.SetTitleWidget(m.formHead)

	m.savedAs = gtk.NewLabel("")
	m.savedAs.SetWrap(true)
	m.savedAs.SetJustify(gtk.JustifyCenter)
	m.savedAs.AddCSSClass("dimmed")
	m.savedAs.AddCSSClass("caption")
	m.plain = gtk.NewButton()
	m.plain.SetHExpand(true)
	m.plain.ConnectClicked(m.with(func(m *manager) {
		if m.once {
			m.connect(false)
		} else {
			m.save()
		}
	}))
	m.suggested = gtk.NewButton()
	m.suggested.SetHExpand(true)
	m.suggested.AddCSSClass("suggested-action")
	m.suggested.ConnectClicked(m.with(func(m *manager) { m.connect(!m.form.conflict) }))
	m.buttons = gtk.NewBox(gtk.OrientationHorizontal, 12)
	m.buttons.Append(m.plain)
	m.buttons.Append(m.suggested)
	foot := gtk.NewBox(gtk.OrientationVertical, 8)
	foot.SetMarginTop(10)
	foot.SetMarginBottom(10)
	foot.SetMarginStart(18)
	foot.SetMarginEnd(18)
	foot.Append(m.savedAs)
	foot.Append(m.buttons)
	page.view.AddBottomBar(foot)
	return page.NavigationPage
}

// titleForm names the form's page.
func (m *manager) titleForm(title string) {
	m.formPage.SetTitle(title)
	m.formHead.SetTitle(title)
}

// openNew makes the form hold a new connection.
func (m *manager) openNew() {
	m.opened++
	m.form.setFromLink(false)
	m.form.hasEditing = false
	m.once = false
	m.titleForm(i18n.Tr("New Connection"))
	m.form.clear()
	m.update()
}

// openSaved shows the saved connection e in the form, to edit it.
func (m *manager) openSaved(e settings.ServerEntry) {
	m.opened++
	m.form.setFromLink(false)
	m.form.fill(e)
	m.edit(e)
	m.update()
}

// openRequested is openSaved for the connection the dialog's request is
// about; the password it brought stands in the place of the saved one.
func (m *manager) openRequested(e settings.ServerEntry) {
	m.openSaved(e)
	if password := m.form.req.Password; password != "" {
		m.form.bring(password, false)
	}
}

// edit makes the form edit the saved connection e.
func (m *manager) edit(e settings.ServerEntry) {
	m.form.editing, m.form.hasEditing = e, true
	m.once = false
	m.titleForm(displayName(e))
}

// push goes from the list to the form.
func (m *manager) push() {
	m.nav.PushByTag(formPageTag)
	m.form.focusAddress(nil)
}

// openPasswords goes from the form to the saved passwords, those of the
// edited connection first.
func (m *manager) openPasswords() *passwordPage {
	page, p := m.c.newPasswordPage(m.toasts)
	page.scroll.SetPropagateNaturalHeight(false) // the dialog stays as it is
	p.start, p.hasStart = accountOf(m.form.editing), true
	wm := m.self
	p.changed = func(a accountPasswords) {
		if m := wm.Value(); m != nil {
			m.form.passwordsChanged(a)
		}
	}
	m.nav.Push(page.NavigationPage)
	p.load()
	return p
}

// resetChannels asks to delete the damaged channel passwords of the edited
// connection.
func (m *manager) resetChannels() {
	wm, key := m.self, accountOf(m.form.editing)
	m.c.askReset(m.nav, weakref.New(m.toasts), key, func() {
		if m := wm.Value(); m != nil && m.form.hasEditing && accountOf(m.form.editing) == key {
			// The button that asked goes, and the focus with it.
			m.form.password.GrabFocus()
			m.form.readPasswords(m.form.editing, false)
		}
	})
}

// setDefault makes Enter press the form's button for the usual way on, as
// long as the form shows.
func (m *manager) setDefault() {
	m.dialog.Do(func(d *adw.Dialog) {
		switch {
		case m.nav.VisiblePageTag() != formPageTag:
			d.SetDefaultWidget(nil)
		case m.once && m.form.conflict:
			d.SetDefaultWidget(m.plain)
		default:
			d.SetDefaultWidget(m.suggested)
		}
	})
}

// update shows what the buttons do with the connection in the form, what
// it is saved as, and whether another saved connection has its address and
// username: then connecting works, but saves nothing. Without a username
// neither works.
func (m *manager) update() {
	f := m.form
	other, conflict := m.c.conflictFor(f)
	f.setConflict(conflict, other)
	f.setRegisteredName(registeredName(m.c.settings.Servers(), serverIdentity{strings.TrimSpace(f.host.Text()), f.typedPort(), f.identityID()}))
	if m.once {
		// TRANSLATORS: Button: connect without saving the connection.
		m.plain.SetLabel(i18n.Tr("Connect Only"))
		m.suggested.SetLabel(i18n.Tr("Save and Connect"))
	} else {
		m.plain.SetLabel(i18n.Tr("Save"))
		m.suggested.SetLabel(i18n.Tr("Connect"))
	}
	named := f.username() != ""
	m.plain.SetSensitive(named && (m.once || !conflict))
	m.suggested.SetSensitive(named && (!m.once || !conflict))

	state := f.passwords.State()
	f.showChannelsRow()
	m.savedAs.SetText(savedAsText(state, f.savedName()))
	m.savedAs.SetVisible(named && !conflict) // else nothing is saved
	m.layoutButtons()
	m.setDefault()
}

// layoutButtons puts the buttons side by side, or below each other, the
// suggested one first, where the narrow dialog has no room for their
// longer texts.
func (m *manager) layoutButtons() {
	if m.narrow && m.once {
		m.buttons.SetOrientation(gtk.OrientationVertical)
		m.buttons.SetSpacing(8)
		m.buttons.ReorderChildAfter(m.plain, m.suggested)
		return
	}
	m.buttons.SetOrientation(gtk.OrientationHorizontal)
	m.buttons.SetSpacing(12)
	m.buttons.SetHomogeneous(true)
	m.buttons.ReorderChildAfter(m.suggested, m.plain)
}

func (m *manager) setNarrow(narrow bool) {
	m.narrow = narrow
	m.list.setNarrow(narrow)
	m.layoutButtons()
}

// showConnection says on both pages which connection connecting ends, and
// marks its account in the list.
func (m *manager) showConnection() {
	host, port, user, ok := m.c.shownConnection()
	for _, b := range m.banners {
		if ok {
			b.SetTitle(fmt.Sprintf(i18n.Tr("Connected to %s. Connecting to another server ends this connection."), m.c.shownName(host, port, user)))
		}
		b.SetRevealed(ok)
	}
	m.list.markConnected(host, port, user, ok)
}

// connect connects to what the form holds, and saves it with save.
func (m *manager) connect(save bool) {
	m.dialog.Do(func(d *adw.Dialog) { m.c.connectFromForm(d, m.form, save) })
}

// save saves the form's connection without connecting: in the place of the
// edited one, or as a new one at the end. Then the list shows again, or
// the dialog closes when it was about this connection only. A problem
// shows in the dialog and leaves the form as it is.
func (m *manager) save() {
	wm, opened, toasts := m.self, m.opened, weakref.New(m.toasts)
	report := func(text string, retry func()) {
		toasts.Do(func(o *adw.ToastOverlay) {
			toast := adw.NewToast(text)
			ui.OfferRetry(toast, retry)
			o.AddToast(toast)
		})
	}
	m.c.saveFromForm(m.form, m.list, report, func() {
		m := wm.Value()
		if m == nil {
			return
		}
		m.showConnection()
		// The user may have gone on to another connection meanwhile.
		if m.opened != opened || m.nav.VisiblePageTag() != formPageTag {
			return
		}
		switch {
		case m.single:
			m.close()
		case !m.nav.Pop(): // nothing was saved before
			m.nav.ReplaceWithTags([]string{listPageTag})
			m.newRow.GrabFocus()
		}
	})
}

// conflictFor returns the saved connection, other than the one the form
// edits, that has the form's address and username.
func (c *Controller) conflictFor(f *connectForm) (settings.ServerEntry, bool) {
	// Only read the port as typed: this runs while the fields change, and
	// taking over the spin row's text from there would garble it.
	h := strings.TrimSpace(f.host.Text())
	if h == "" {
		return settings.ServerEntry{}, false
	}
	port, user := f.typedPort(), f.username()
	for _, s := range c.settings.Servers() {
		if !sameAccount(s, h, port, user) {
			continue
		}
		if f.hasEditing && sameAccount(s, f.editing.Host, f.editing.Port, f.editing.Username) {
			continue
		}
		return s, true
	}
	return settings.ServerEntry{}, false
}

// displayName is how a saved connection is called: its label, or
// username@address.
func displayName(e settings.ServerEntry) string {
	if e.Label != "" {
		return e.Label
	}
	return e.Name
}
