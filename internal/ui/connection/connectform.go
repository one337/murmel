package connection

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/avatarpick"
	"github.com/one337/murmel/internal/ui/identities"
	"github.com/one337/murmel/internal/ui/secrets"
	"github.com/one337/murmel/internal/ui/standardname"
	"github.com/one337/murmel/internal/ui/weakref"
)

// connectForm is the form of the Server Manager: who connects where, the
// server and the identity. It lives as long as the dialog (weakref.Owned); the closures of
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
	notice          *keyringNotice // why the saved passwords do not show
	refused         bool           // the user did not unlock the keyring for them
	keyringOpened   func()

	idList        []certs.IdentityMeta
	certs         *certs.Manager
	unread        string // the id in idList that selectSaved put there ("": none)
	listed        bool   // the stored certificates could be read
	identityStore *gtk.StringList
	identityRow   *adw.ComboRow

	passwords secrets.Passwords

	// editing is the saved connection the form edits (hasEditing false:
	// a new one).
	editing    settings.ServerEntry
	hasEditing bool

	// channels says how many channel passwords are kept for the edited
	// connection and opens them (openPasswords). filled: the password field
	// holds what is saved (see fill), not what a link brought.
	channels      *adw.ActionRow
	openPasswords func()
	resetChannels func() // asks to delete damaged channel passwords
	filled        bool
	reads         int // counts the times what is saved was read

	// conflict: the address and username belong to another saved
	// connection, named in conflictNote.
	conflict     bool
	conflictNote *gtk.Label
	// nameNote tells the name the server uses instead of the username.
	nameNote *gtk.Label
	// linkNote tells why a link that names no username opened the saved
	// connection.
	linkNote *gtk.Label
	// changed runs when the address, port or username changes, or where
	// passwords are kept.
	changed func()

	avatars       *avatarpick.Store
	defaultAvatar []byte
	avatarRow     *avatarpick.Row
	avatarChanged bool

	who     *adw.PreferencesGroup // address and username
	server  *adw.PreferencesGroup
	account *adw.PreferencesGroup // certificate and avatar
}

// newConnectForm builds the form for req inside dialog (the parent of the
// certificate dialogs it opens); ctx ends when the dialog closes.
func (c *Controller) newConnectForm(dialog *adw.Dialog, ctx context.Context, req ui.ConnectRequest) *connectForm {
	f := &connectForm{ctx: ctx, req: req, reqPort: req.Port, passwords: c.passwords, certs: c.certs, keyringOpened: c.keyringOpened}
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

	// --- Address and username, all most connections need
	f.host = adw.NewEntryRow()
	f.host.SetTitle(i18n.Tr("Address"))
	f.host.SetText(req.Host)
	f.user = adw.NewEntryRow()
	f.defaultUser = standardname.Or(c.settings.DefaultUsername())
	if req.Username == "" {
		req.Username = f.defaultUser
	}
	f.user.SetTitle(i18n.Tr("Username"))
	f.user.SetText(req.Username)
	standardname.Attach(f.user, nil)
	f.who = adw.NewPreferencesGroup()
	f.who.Add(f.host)
	f.who.Add(f.user)
	f.conflictNote, f.nameNote, f.linkNote = newFormNote(), newFormNote(), newFormNote()

	// --- Server group
	f.label = adw.NewEntryRow()
	f.label.SetTitle(i18n.Tr("Label (optional)"))

	f.port = adw.NewSpinRow(gtk.NewAdjustment(float64(f.reqPort), 1, 65535, 1, 100, 0), 1, 0)
	f.port.SetTitle(i18n.Tr("Port"))
	f.port.SetNumeric(true)

	f.password = adw.NewPasswordEntryRow()
	f.password.SetText(req.Password)
	f.updatePasswordTitle()
	f.password.ConnectChanged(with(func(f *connectForm) {
		if !f.settingPassword {
			f.pwField.edited()
		}
	}))
	f.notice = newKeyringNotice(with((*connectForm).readAgain))

	f.server = adw.NewPreferencesGroup()
	f.server.SetTitle(i18n.Tr("Server"))
	f.server.Add(f.label)
	f.server.Add(f.port)
	f.server.Add(f.password)
	f.server.Add(f.notice.row)

	f.channels = adw.NewActionRow()
	f.channels.SetTitle(i18n.Tr("Channel Passwords"))
	f.channels.SetActivatable(true)
	f.channels.AddSuffix(gtk.NewImageFromIconName("go-next-symbolic"))
	f.channels.ConnectActivated(with(func(f *connectForm) {
		if f.openPasswords != nil {
			f.openPasswords()
		}
	}))
	f.server.Add(f.channels)

	// --- Identity group
	f.account = adw.NewPreferencesGroup()
	f.account.SetTitle(i18n.Tr("Identity"))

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
			name := f.username()
			if name == standardname.Name {
				name = "" // no name of the user's own
			}
			identities.ShowCreate(dialog, c.certs, name, f.addIdentity)
		})
	}))
	f.identityRow.AddSuffix(createBtn)

	changed := with(func(f *connectForm) {
		if f.changed != nil {
			f.changed()
		}
	})
	f.host.ConnectChanged(changed)
	f.port.ConnectChanged(changed)
	f.user.ConnectChanged(changed)
	coreglib.BaseObject(f.identityRow).NotifyProperty("selected", changed)
	updatePasswordTitle := with((*connectForm).updatePasswordTitle)
	bus.SubscribeCtx(ctx, c.appBus, func(bus.PasswordStorageChanged) {
		changed()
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

	f.account.Add(f.identityRow)
	f.avatarRow.AddTo(f.account)

	f.host.ConnectChanged(with(func(f *connectForm) { f.host.RemoveCSSClass("error") }))
	return f
}

// setPassword sets the password field without counting as the user's edit.
func (f *connectForm) setPassword(pw string) {
	f.settingPassword = true
	f.password.SetText(pw)
	f.settingPassword = false
}

// bring puts a password into the field that is not the saved one: a link
// brought it, or the attempt before used it. typed: it counts as typed here.
func (f *connectForm) bring(password string, typed bool) {
	f.setPassword(password)
	f.pwField.edited()
	f.pwField.typed = typed
	f.filled = false
}

// identityNote shows problem as the Identity group's description, or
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

// selectSaved selects the certificate id of a saved connection or of an
// attempt. One that is there but cannot be read gets an item that says so:
// saving then keeps it, and connecting does not go on without it.
func (f *connectForm) selectSaved(id string) {
	f.dropUnread()
	f.selectIdentity(id)
	if id == "" || f.identityRow.Selected() != 0 {
		return
	}
	identity, err := f.certs.Load(id)
	switch {
	case err == nil: // only the list could not be read
		f.addIdentity(identity.Meta)
	case !errors.Is(err, fs.ErrNotExist): // else it was deleted
		slog.Warn("connect: saved certificate not read", "id", id, "err", err)
		f.unread = id
		f.addIdentity(certs.IdentityMeta{ID: id, Name: i18n.Tr("Couldn't read certificate")})
	}
}

// dropUnread takes away the item for a certificate that could not be read.
func (f *connectForm) dropUnread() {
	i := slices.IndexFunc(f.idList, func(m certs.IdentityMeta) bool { return f.unread != "" && m.ID == f.unread })
	f.unread = ""
	if i < 0 {
		return
	}
	selected := f.identityRow.Selected() == uint(i+1)
	f.idList = slices.Delete(f.idList, i, i+1)
	f.identityStore.Remove(uint(i + 1))
	if selected { // else the row stays with what is selected
		f.identityRow.SetSelected(0)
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

// username is the username the form connects and saves with; without one the
// buttons for that are off (manager.update).
func (f *connectForm) username() string { return strings.TrimSpace(f.user.Text()) }

// savedName is what the form's connection is saved as; before an address
// is typed, a word stands in its place.
func (f *connectForm) savedName() string {
	host := strings.TrimSpace(f.host.Text())
	if host == "" {
		// TRANSLATORS: Stands for the server's address in "username@address"
		// while none is typed.
		return savedName(f.username(), i18n.Tr("address"), 0)
	}
	return savedName(f.username(), host, f.typedPort())
}

// setConflict shows whether the address and username belong to the other
// saved connection other. That is no mistake (connecting works), so it is
// a plain note.
func (f *connectForm) setConflict(on bool, other settings.ServerEntry) {
	f.conflict = on
	if on {
		// TRANSLATORS: %s is a saved connection, as username@address.
		f.conflictNote.SetText(fmt.Sprintf(i18n.Tr("Already saved: %s. You can connect, but nothing will be saved."), other.Name))
	}
	f.conflictNote.SetVisible(on)
}

// newFormNote is a line above or below the address and username, hidden at
// first.
func newFormNote() *gtk.Label {
	l := gtk.NewLabel("")
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapWordChar)
	l.SetXAlign(0)
	l.AddCSSClass("dimmed")
	l.AddCSSClass("caption")
	l.SetVisible(false)
	return l
}

// setRegisteredName tells the name the server uses for the chosen
// certificate where that is not the username of the form.
func (f *connectForm) setRegisteredName(name string) {
	on := name != "" && name != f.username()
	text := ""
	if on {
		// TRANSLATORS: Below the username of a connection; %s is another
		// username, the one the server uses.
		text = fmt.Sprintf(i18n.Tr("On this server, you are registered as %s."), name)
	}
	f.nameNote.SetText(text)
	f.nameNote.SetVisible(on)
	f.describeUser()
}

// setFromLink shows, or hides, why a link that names no username opened the
// saved connection.
func (f *connectForm) setFromLink(on bool) {
	text := ""
	if on {
		text = i18n.Tr("The link names no username, so your saved connection is used.")
	}
	f.linkNote.SetText(text)
	f.linkNote.SetVisible(on)
	f.describeUser()
}

// describeUser tells screen readers the notes about the username at its
// field.
func (f *connectForm) describeUser() {
	var notes []string
	for _, l := range []*gtk.Label{f.linkNote, f.nameNote} {
		if text := l.Text(); text != "" {
			notes = append(notes, text)
		}
	}
	field := f.user.Delegate()
	if len(notes) == 0 {
		field.ResetProperty(gtk.AccessiblePropertyDescription)
		return
	}
	field.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription}, []coreglib.Value{*coreglib.NewValue(strings.Join(notes, " "))})
}

// savedAsText says what the connection is saved as, and where its password
// goes when that is not the keyring.
func savedAsText(state secrets.State, name string) string {
	switch state {
	case secrets.NoKeyring:
		return fmt.Sprintf(i18n.Tr("Will be saved as %s, without the password"), name)
	case secrets.InFile:
		return fmt.Sprintf(i18n.Tr("Will be saved as %s, the password in an unencrypted file"), name)
	}
	return fmt.Sprintf(i18n.Tr("Will be saved as %s"), name)
}

// focusFrames is how many frames focusAddress looks for GTK's selection.
const focusFrames = 10

// focusAddress puts the focus into the address, behind what it holds: GTK
// would select that, and the first key typed would replace it. GTK focuses
// the field once more while the page's first frames are made, and selects
// again then. narrowed (nil on a page that comes in later) says whether the
// dialog has changed to its narrow layout: when it does so while it opens,
// the focus goes on to the next field, and is taken back once.
func (f *connectForm) focusAddress(narrowed func() bool) {
	f.host.GrabFocus()
	f.host.SetPosition(-1)
	frames, ref := 0, weakref.New(f.host)
	f.host.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		frames++
		again := false
		ref.Do(func(host *adw.EntryRow) {
			if narrowed != nil && narrowed() && host.FocusChild() == nil {
				narrowed = nil
				host.GrabFocus()
			}
			if _, _, again = host.SelectionBounds(); again {
				host.SetPosition(-1)
			}
		})
		return (!again || narrowed != nil) && frames < focusFrames
	})
}

// showUnreadable says below the password field why the saved passwords
// could not be read (empty: they could), in the place of the row about the
// channel passwords.
func (f *connectForm) showUnreadable(why unreadable) {
	if why.title == "" && f.notice.button.HasFocus() {
		f.password.GrabFocus()
	}
	f.notice.say(why)
	f.showChannelsRow()
}

// showChannelsRow shows the row about channel passwords for a saved
// connection, unless there is no keyring or it could not be read.
func (f *connectForm) showChannelsRow() {
	f.channels.SetVisible(f.hasEditing && f.passwords.State() != secrets.NoKeyring && f.notice.why.title == "")
}

// updatePasswordTitle names the password field: while passwords cannot be
// saved, it says so.
func (f *connectForm) updatePasswordTitle() {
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
	f.selectSaved(e.IdentityID)
	f.setPassword("")
	f.showUnreadable(unreadable{})
	f.avatarRow.SetData(f.avatars.Load(avatarpick.AccountKey(e.Host, e.Port, e.Username)))
	f.avatarChanged = false
	f.refused = false
	f.filled = true
	f.channelsSay("")
	if f.passwords.State() == secrets.NoKeyring {
		return // nothing saved, nothing to wait for
	}
	f.pwField.startLookup()
	f.readPasswords(e, false)
}

// readAgain is the notice's button: it asks to unlock the keyring if that is
// locked, and reads the passwords of the edited connection again. Damaged
// channel passwords it offers to delete.
func (f *connectForm) readAgain() {
	if f.notice.busy {
		return
	}
	if f.notice.why.damaged {
		if f.resetChannels != nil {
			f.resetChannels()
		}
		return
	}
	f.notice.busy = true // turned off, the button would lose the focus
	f.readPasswords(f.editing, true)
}

// readPasswords reads the passwords saved for e, with unlock after asking to
// unlock the keyring: some are never unlocked by reading. A password typed
// meanwhile or before stays.
func (f *connectForm) readPasswords(e settings.ServerEntry, unlock bool) {
	key, gen := accountOf(e), f.pwField.gen
	f.reads++
	read := f.reads
	go func() {
		var pw string
		var err error
		if unlock {
			err = f.passwords.Unlock()
		}
		if err == nil {
			pw, err = f.passwords.Lookup(key)
		}
		if err != nil {
			slog.Info("keyring lookup failed", "err", err)
		}
		// Only from a keyring that is open: some would ask once more.
		var channels []secrets.ChannelPassword
		cerr := err
		if err == nil {
			if channels, cerr = f.passwords.Channels(key); cerr != nil {
				slog.Info("keyring: channel passwords not read", "err", cerr)
			}
		}
		why := whyUnreadable(cerr)
		glib.IdleAdd(func() bool {
			// Only if the dialog is open and still about this connection.
			if f.ctx.Err() != nil || !f.hasEditing || accountOf(f.editing) != key {
				return false
			}
			if read == f.reads { // else the page with them knows better
				f.refused = secrets.KindOf(cerr) == secrets.Refused
				if cerr == nil {
					f.showChannels(len(channels))
					if unlock {
						f.keyringOpened()
					}
				}
				f.showUnreadable(why)
			}
			if f.pwField.lookupDone(gen, err == nil) {
				f.setPassword(pw)
			}
			return false
		})
	}()
}

// showChannels says how many channel passwords are kept.
func (f *connectForm) showChannels(n int) {
	text := i18n.Tr("None saved")
	if n > 0 {
		// TRANSLATORS: Below "Channel Passwords".
		text = fmt.Sprintf(i18n.TrN("%d saved", "%d saved", n), n)
	}
	f.channelsSay(text)
}

// channelsSay shows text in the row about channel passwords, and tells it to
// screen readers, which do not get the row's subtitle by itself.
func (f *connectForm) channelsSay(text string) {
	f.channels.SetSubtitle(text)
	f.channels.ResetRelation(gtk.AccessibleRelationDescribedBy)
	f.channels.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription}, []coreglib.Value{*coreglib.NewValue(text)})
}

// passwordsChanged takes over the passwords a of the edited connection,
// read or changed on the page with the saved ones. A typed one stays.
func (f *connectForm) passwordsChanged(a accountPasswords) {
	if !f.hasEditing || accountOf(a.entry) != accountOf(f.editing) {
		return
	}
	f.reads++
	f.showChannels(len(a.channels))
	f.refused = false
	f.showUnreadable(unreadable{})
	if !f.filled || f.pwField.typed {
		return
	}
	f.pwField.lookupDone(f.pwField.startLookup(), true)
	f.setPassword(a.server)
}

// clear empties the form for a new connection.
func (f *connectForm) clear() {
	f.label.SetText("")
	f.host.SetText("")
	f.port.SetValue(float64(ui.DefaultPort))
	f.user.SetText(f.defaultUser)
	f.dropUnread()
	f.pwField.startLookup()
	f.pwField.lookupDone(f.pwField.gen, true)
	f.setPassword("")
	f.showUnreadable(unreadable{})
	f.avatarRow.SetData(nil)
	f.avatarChanged = false
	f.refused = false
	f.filled = false
}

// connectFromForm connects to what the form holds, and saves it with save;
// it closes dialog unless the form is incomplete or the selected certificate cannot
// be loaded.
func (c *Controller) connectFromForm(dialog *adw.Dialog, f *connectForm, save bool) {
	h := strings.TrimSpace(f.host.Text())
	if h == "" {
		f.host.AddCSSClass("error")
		f.host.GrabFocus()
		return
	}
	p := f.formPort()
	user := f.username()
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
	editing := f.hasEditing && save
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
	case save:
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
		rememberPassword: save && f.pwField.known() && (!editing || f.pwField.typed),
		// Where the saved password could not be read (or is still loading),
		// those of the channels are only read once one is needed.
		skipChannels:    !f.pwField.known(),
		refused:         f.refused,
		dropPassword:    dropPassword,
		hasDropPassword: hasDrop,
		unsaved:         !save,
		avatar:          f.avatarRow.Data(),
		avatarChosen:    f.avatarChanged,
	}
	if f.pwField.typed || (!f.filled && password != "") {
		params.given = &givenPassword{text: password, typed: f.pwField.typed}
	}
	// A link's channel applies only to the server the link named.
	if strings.EqualFold(h, f.req.Host) && p == f.reqPort {
		params.channelPath = f.req.ChannelPath
	}
	c.startDial(params)
}
