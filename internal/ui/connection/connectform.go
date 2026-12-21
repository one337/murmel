package connection

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/avatarpick"
	"github.com/one337/murmel/internal/ui/identities"
	"github.com/one337/murmel/internal/ui/secrets"
	"github.com/one337/murmel/internal/ui/weakref"
)

// connectForm is the form of the connect dialog: the server and account
// groups. It lives as long as the dialog (weakref.Owned); the closures of
// its widgets reach it through a weak pointer. Main loop only.
type connectForm struct {
	ctx     context.Context // ends when the dialog closes
	req     ui.ConnectRequest
	reqPort int // the request's port, or the default port

	label    *adw.EntryRow
	host     *adw.EntryRow
	port     *adw.SpinRow
	password *adw.PasswordEntryRow
	user     *adw.EntryRow
	// defaultUser is filled in as the username of a new connection.
	defaultUser string

	// pwField says whether the field may update the keyring; text set by
	// the form itself (setPassword) does not count as the user's edit.
	pwField         passwordField
	settingPassword bool
	unreadable      string // why the saved password could not be read, or ""

	idList        []certs.IdentityMeta
	listed        bool // the stored certificates could be read
	identityStore *gtk.StringList
	identityRow   *adw.ComboRow

	saveRow   *adw.SwitchRow
	passwords secrets.Passwords

	// editing is the saved connection the form edits (hasEditing false:
	// a new one).
	editing    settings.ServerEntry
	hasEditing bool
	bar        *editBar // says what the form edits

	// conflict: the address and username belong to another saved
	// connection (named in conflictNote); Save Connection is off and
	// insensitive meanwhile and goes back to saveBefore afterwards.
	conflict      bool
	saveBefore    bool
	conflictNote  *gtk.Label
	conflictCheck func() // looks again whether there is a conflict

	avatars       *avatarpick.Store
	defaultAvatar []byte
	avatarRow     *avatarpick.Row
	avatarChanged bool

	server  *adw.PreferencesGroup
	account *adw.PreferencesGroup
}

// newConnectForm builds the form for req inside dialog (the parent of the
// certificate dialogs it opens); ctx ends when the dialog closes.
func (c *Controller) newConnectForm(dialog *adw.Dialog, ctx context.Context, req ui.ConnectRequest) *connectForm {
	f := &connectForm{ctx: ctx, req: req, reqPort: req.Port, passwords: c.passwords}
	if f.reqPort == 0 {
		f.reqPort = ui.DefaultPort
	}
	// The widgets' closures hold the form and the dialog only weakly.
	wf := weakref.Owned(dialog, f)
	dialogRef := weakref.New(dialog)
	with := func(fn func(f *connectForm)) func() {
		return func() {
			if f := wf.Value(); f != nil {
				fn(f)
			}
		}
	}

	// --- Server group
	f.label = adw.NewEntryRow()
	f.label.SetTitle(i18n.Tr("Label (optional)"))

	f.host = adw.NewEntryRow()
	f.host.SetTitle(i18n.Tr("Address"))
	f.host.SetText(req.Host)

	f.port = adw.NewSpinRow(gtk.NewAdjustment(float64(f.reqPort), 1, 65535, 1, 100, 0), 1, 0)
	f.port.SetTitle(i18n.Tr("Port"))
	f.port.SetNumeric(true)

	f.password = adw.NewPasswordEntryRow()
	f.password.SetText(req.Password)
	f.showUnreadable("")
	f.password.ConnectChanged(with(func(f *connectForm) {
		if !f.settingPassword {
			f.pwField.edited()
			f.showUnreadable("")
		}
	}))

	f.server = adw.NewPreferencesGroup()
	f.server.SetTitle(i18n.Tr("Server"))
	f.conflictNote = gtk.NewLabel("")
	f.conflictNote.SetWrap(true)
	f.conflictNote.SetXAlign(0)
	f.conflictNote.AddCSSClass("error")
	f.conflictNote.AddCSSClass("caption")
	f.conflictNote.SetVisible(false)

	f.server.Add(f.label)
	f.server.Add(f.host)
	f.server.Add(f.port)
	f.server.Add(f.password)

	// --- Account group
	f.account = adw.NewPreferencesGroup()
	f.account.SetTitle(i18n.Tr("Account"))
	f.user = adw.NewEntryRow()
	f.user.SetTitle(i18n.Tr("Username"))
	f.defaultUser = c.settings.DefaultUsername()
	if req.Username == "" {
		req.Username = f.defaultUser
	}
	f.user.SetText(req.Username)

	// Certificate picker: "None" + stored idList. The import row below
	// adds a certificate file to the store and selects it.
	var err error
	f.idList, err = c.certs.List()
	f.listed = err == nil
	if err != nil {
		slog.Warn("connect: certificates not listed", "err", err)
	}
	f.identityStore = gtk.NewStringList([]string{i18n.Tr("None (anonymous)")})
	for _, id := range f.idList {
		f.identityStore.Append(id.Name)
	}
	f.identityRow = adw.NewComboRow()
	f.identityRow.SetTitle(i18n.Tr("User Certificate"))
	// The chosen certificate shows in full as the subtitle; notes about
	// the certificates go to the group's description.
	f.identityRow.SetUseSubtitle(true)
	f.identityRow.SetModel(f.identityStore)
	f.identityNote("")
	coreglib.BaseObject(f.identityRow).NotifyProperty("selected", with(func(f *connectForm) { f.identityNote("") }))
	f.selectIdentity(c.settings.LastIdentity())

	// Import button inside the certificate row keeps the form compact.
	importBtn := gtk.NewButtonFromIconName("document-open-symbolic")
	importBtn.AddCSSClass("flat")
	importBtn.SetVAlign(gtk.AlignCenter)
	importBtn.SetTooltipText(i18n.Tr("Import a certificate, for example a backup from the official Mumble client (.p12)"))
	importBtn.ConnectClicked(with(func(f *connectForm) {
		dialogRef.Do(func(dialog *adw.Dialog) { c.pickCertificateFile(dialog, f.importedIdentity) })
	}))
	f.identityRow.AddSuffix(importBtn)

	createBtn := gtk.NewButtonFromIconName("list-add-symbolic")
	createBtn.AddCSSClass("flat")
	createBtn.SetVAlign(gtk.AlignCenter)
	createBtn.SetTooltipText(i18n.Tr("Create a new certificate"))
	createBtn.ConnectClicked(with(func(f *connectForm) {
		dialogRef.Do(func(dialog *adw.Dialog) {
			identities.ShowCreate(dialog, c.certs, strings.TrimSpace(f.user.Text()), f.addIdentity)
		})
	}))
	f.identityRow.AddSuffix(createBtn)

	// --- Save switch: the name preview follows the form.
	f.saveRow = adw.NewSwitchRow()
	f.saveRow.SetTitle(i18n.Tr("Save Connection"))
	f.saveRow.SetActive(true)
	updateSaveName := with((*connectForm).updateSaveName)
	f.host.ConnectChanged(updateSaveName)
	f.port.ConnectChanged(updateSaveName)
	f.user.ConnectChanged(updateSaveName)
	f.updateSaveName()
	updatePasswordTitle := with((*connectForm).updatePasswordTitle)
	bus.SubscribeCtx(ctx, c.appBus, func(bus.PasswordStorageChanged) {
		updateSaveName()
		updatePasswordTitle()
	})

	// Optional avatar for this account; without one the default avatar
	// (Preferences) is sent.
	f.avatars = c.avatarStore()
	f.defaultAvatar = f.avatars.Load(avatarpick.DefaultKey)
	unset := i18n.Tr("Optional")
	if f.defaultAvatar != nil {
		unset = i18n.Tr("Optional - otherwise your default avatar is used")
	}
	f.avatarRow = avatarpick.NewRow(i18n.Tr("Avatar"), req.Username, unset, func([]byte) {
		with(func(f *connectForm) { f.avatarChanged = true })()
	})
	f.avatarRow.SetFallback(f.defaultAvatar)
	if req.Host != "" {
		f.avatarRow.SetData(f.avatars.Load(avatarpick.AccountKey(req.Host, f.reqPort, req.Username)))
	}
	f.user.ConnectChanged(with(func(f *connectForm) { f.avatarRow.SetName(f.user.Text()) }))

	f.account.Add(f.user)
	f.avatarRow.AddTo(f.account)
	f.account.Add(f.identityRow)
	f.account.Add(f.saveRow)

	f.host.ConnectChanged(with(func(f *connectForm) { f.host.RemoveCSSClass("error") }))
	return f
}

// setPassword sets the password field without counting as the user's edit.
func (f *connectForm) setPassword(pw string) {
	f.settingPassword = true
	f.password.SetText(pw)
	f.settingPassword = false
}

// identityNote shows problem as the Account group's description, or
// (problem "") that the stored certificates could not be read, if so.
func (f *connectForm) identityNote(problem string) {
	if problem == "" && !f.listed {
		problem = i18n.Tr("Your certificates could not be read.")
	}
	f.account.SetDescription(problem)
}

// rememberIdentity says whether connecting stores id as the last used
// certificate: not when the stored certificates could not be read and
// none is selected, so a read error does not make Murmel forget it.
func rememberIdentity(listed bool, id string) bool {
	return listed || id != ""
}

// selectIdentity selects the certificate with id, or "None".
func (f *connectForm) selectIdentity(id string) {
	f.identityRow.SetSelected(0)
	for i, m := range f.idList {
		if m.ID == id {
			f.identityRow.SetSelected(uint(i + 1))
			return
		}
	}
}

// importedIdentity adds an imported certificate and selects it, or
// selects the stored one and says so when it was imported before.
func (f *connectForm) importedIdentity(meta certs.IdentityMeta, existing bool) {
	if !existing {
		f.addIdentity(meta)
		return
	}
	f.selectIdentity(meta.ID)
	note := fmt.Sprintf(i18n.Tr("This certificate is already saved as “%s”."), meta.Name)
	f.account.SetDescription(note)
	f.identityRow.Announce(note, gtk.AccessibleAnnouncementPriorityMedium)
}

// addIdentity adds an imported or created certificate and selects it.
func (f *connectForm) addIdentity(meta certs.IdentityMeta) {
	f.idList = append(f.idList, meta)
	f.identityStore.Append(meta.Name)
	f.identityRow.SetSelected(uint(len(f.idList)))
}

// typedPort is the port as typed so far, for the name preview: the field
// takes typed text only when it is confirmed or left.
func (f *connectForm) typedPort() int {
	if p, err := strconv.Atoi(strings.TrimSpace(f.port.Text())); err == nil && p >= 1 && p <= 65535 {
		return p
	}
	return int(f.port.Value())
}

// formPort takes over typed text and returns the port (1–65535).
func (f *connectForm) formPort() int {
	f.port.Update()
	return int(f.port.Value())
}

func (f *connectForm) updateSaveName() {
	state := f.passwords.State()
	name := ""
	if strings.TrimSpace(f.host.Text()) != "" {
		name = savedName(strings.TrimSpace(f.user.Text()), strings.TrimSpace(f.host.Text()), f.typedPort())
	}
	f.saveRow.SetSubtitle(saveSubtitle(state, name))
	if f.conflict {
		f.saveRow.SetSubtitle(i18n.Tr("Not possible: address and username are already saved"))
	}
	if f.conflictCheck != nil {
		f.conflictCheck()
	}
}

// keyFields are the fields that make up a saved connection's account.
type keyFields struct{ host, port, user bool }

// setConflict shows whether the address and username belong to the other
// saved connection other: Save Connection goes off and insensitive (and
// back to how it was afterwards), a note names the other connection, and
// the fields in mark show as wrong.
func (f *connectForm) setConflict(on bool, other settings.ServerEntry, mark keyFields) {
	f.markKeyFields(mark)
	if on == f.conflict {
		if on {
			f.conflictNote.SetText(fmt.Sprintf(conflictText(), other.Name))
		}
		return
	}
	f.conflict = on
	if on {
		f.saveBefore = f.saveRow.Active()
		f.saveRow.SetActive(false)
		f.saveRow.SetSensitive(false)
		f.saveRow.SetSubtitle(i18n.Tr("Not possible: address and username are already saved"))
		f.conflictNote.SetText(fmt.Sprintf(conflictText(), other.Name))
		f.conflictNote.SetVisible(true)
		return
	}
	f.saveRow.SetSensitive(true)
	f.saveRow.SetActive(f.saveBefore)
	f.conflictNote.SetVisible(false)
	f.updateSaveName()
}

// markKeyFields shows the fields in mark as wrong, the others not.
func (f *connectForm) markKeyFields(mark keyFields) {
	for _, x := range []struct {
		w interface {
			AddCSSClass(string)
			RemoveCSSClass(string)
		}
		on bool
	}{{f.host, mark.host}, {f.port, mark.port}, {f.user, mark.user}} {
		if x.on {
			x.w.AddCSSClass("error")
		} else {
			x.w.RemoveCSSClass("error")
		}
	}
}

// conflictText says which saved connection already has the address and
// username.
func conflictText() string {
	// TRANSLATORS: %s is the other saved connection, as username@address.
	return i18n.Tr("Another saved connection already uses this address and username: %s.")
}

// saveSubtitle says under "Save Connection" what the connection is saved
// as (name, or the pattern while no address is typed) and where its
// password goes.
func saveSubtitle(state secrets.State, name string) string {
	if name == "" {
		switch state {
		case secrets.NoKeyring:
			return i18n.Tr("Saved as username@address, without the password")
		case secrets.InFile:
			return i18n.Tr("Saved as username@address, the password in an unencrypted file")
		}
		return i18n.Tr("Saved as username@address")
	}
	switch state {
	case secrets.NoKeyring:
		return fmt.Sprintf(i18n.Tr("Saved as %s, without the password"), name)
	case secrets.InFile:
		return fmt.Sprintf(i18n.Tr("Saved as %s, the password in an unencrypted file"), name)
	}
	return fmt.Sprintf(i18n.Tr("Saved as %s"), name)
}

// showUnreadable says in the password field's title why the saved password
// could not be read (see unreadableTitle; "" when it could); screen readers
// are told as well.
func (f *connectForm) showUnreadable(title string) {
	f.unreadable = title
	f.updatePasswordTitle()
	if title != "" {
		announce(f.password, title)
	}
}

// updatePasswordTitle names the password field: why the saved password
// could not be read, or, while passwords cannot be saved, that it is not
// saved.
func (f *connectForm) updatePasswordTitle() {
	if f.unreadable != "" {
		f.password.SetTitle(f.unreadable)
		f.password.AddCSSClass("warning")
		return
	}
	f.password.RemoveCSSClass("warning")
	if f.passwords.State() == secrets.NoKeyring {
		f.password.SetTitle(i18n.Tr("Server Password (not saved)"))
		return
	}
	f.password.SetTitle(i18n.Tr("Server Password"))
}

// fill shows a saved connection in the form; the password comes from where
// passwords are saved.
func (f *connectForm) fill(e settings.ServerEntry) {
	f.label.SetText(e.Label)
	f.host.SetText(e.Host)
	f.port.SetValue(float64(e.Port))
	f.user.SetText(e.Username)
	f.selectIdentity(e.IdentityID)
	f.setPassword("")
	f.showUnreadable("")
	f.saveRow.SetActive(true)
	f.avatarRow.SetData(f.avatars.Load(avatarpick.AccountKey(e.Host, e.Port, e.Username)))
	f.avatarChanged = false
	if f.passwords.State() == secrets.NoKeyring {
		return // nothing saved, nothing to wait for
	}
	key := secrets.Key{Host: e.Host, Port: e.Port, Username: e.Username}
	gen := f.pwField.startLookup()
	go func() {
		pw, err := f.passwords.Lookup(key)
		if err != nil {
			slog.Info("keyring lookup failed", "err", err)
		}
		unreadable := unreadableTitle(err)
		glib.IdleAdd(func() bool {
			// Only if the dialog is open and still shows this account.
			if f.ctx.Err() != nil || f.host.Text() != e.Host || f.user.Text() != e.Username {
				return false
			}
			if f.pwField.lookupDone(gen, err == nil) {
				f.setPassword(pw)
			} else if unreadable != "" && f.pwField.pending && f.pwField.gen == gen {
				f.showUnreadable(unreadable)
			}
			return false
		})
	}()
}

// clear empties the form for a new connection.
func (f *connectForm) clear() {
	f.label.SetText("")
	f.host.SetText("")
	f.port.SetValue(float64(ui.DefaultPort))
	f.user.SetText(f.defaultUser)
	f.pwField.startLookup()
	f.pwField.lookupDone(f.pwField.gen, true)
	f.setPassword("")
	f.showUnreadable("")
	f.saveRow.SetActive(true)
	f.avatarRow.SetData(nil)
	f.avatarChanged = false
}

// connectFromForm saves what the form asks for and connects; it closes
// dialog unless the form is incomplete or the selected certificate cannot
// be loaded.
func (c *Controller) connectFromForm(dialog *adw.Dialog, f *connectForm) {
	h := strings.TrimSpace(f.host.Text())
	if h == "" {
		f.host.AddCSSClass("error")
		f.host.GrabFocus()
		return
	}
	p := f.formPort()
	user := strings.TrimSpace(f.user.Text())
	if user == "" {
		user = "Murmel"
	}
	password := f.password.Text()

	var identity *certs.Identity
	identityID := ""
	sel := int(f.identityRow.Selected())
	if sel > 0 && sel-1 < len(f.idList) {
		id, err := c.certs.Load(f.idList[sel-1].ID)
		if err != nil {
			// Never connect anonymously instead of with the chosen certificate.
			slog.Warn("connect: certificate not loaded", "id", f.idList[sel-1].ID, "err", err)
			f.identityNote(i18n.Tr("This certificate could not be loaded."))
			return
		}
		identity = id
		identityID = f.idList[sel-1].ID
	}
	if rememberIdentity(f.listed, identityID) {
		c.settings.SetLastIdentity(identityID)
	}

	texture := f.avatarRow.Data()
	editing := f.hasEditing && f.saveRow.Active()
	var dropPassword secrets.Key
	var hasDrop bool
	switch {
	case editing:
		// The edited entry is changed in its place. A typed password is
		// stored once the server accepts it (then the old account's is
		// removed); a stored one moves along with a changed account.
		e, _ := f.formEntry()
		d := edit{old: accountOf(f.editing), hasOld: true, e: e, avatar: texture, setAvatar: f.avatarChanged}
		if f.pwField.typed {
			dropPassword, hasDrop = d.old, d.moved()
		} else {
			d.pw = pwMove
		}
		c.storeEdit(d, func(text string, retry func()) { c.appBus.Emit(bus.PasswordProblem{Text: text, Retry: retry}) }, func(bool) {})
	case f.saveRow.Active():
		if f.avatarChanged || texture != nil {
			if err := f.avatars.Save(avatarpick.AccountKey(h, p, user), texture); err != nil {
				slog.Info("avatar not saved", "err", err)
			}
		}
		c.saveServerEntry(settings.ServerEntry{
			Name:       savedName(user, h, p),
			Host:       h,
			Port:       p,
			Username:   user,
			IdentityID: identityID,
			Label:      strings.TrimSpace(f.label.Text()),
		})
	}
	if texture == nil {
		texture = f.defaultAvatar
	}

	dialog.Close()
	params := &dialParams{
		addr:     net.JoinHostPort(h, strconv.Itoa(p)),
		username: user,
		password: password,
		identity: identity,
		texture:  texture,
		// The password reaches the keyring only once the server
		// accepted it, and not while the saved one is still loading; an
		// edited entry stores only a typed one (a stored one moved along).
		rememberPassword: f.saveRow.Active() && f.pwField.known() && (!editing || f.pwField.typed),
		dropPassword:     dropPassword,
		hasDropPassword:  hasDrop,
	}
	// A link's channel applies only to the server the link named.
	if strings.EqualFold(h, f.req.Host) && p == f.reqPort {
		params.channelPath = f.req.ChannelPath
	}
	c.startDial(params)
}
