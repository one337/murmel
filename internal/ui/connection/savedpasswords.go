package connection

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"weak"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
	"github.com/one337/murmel/internal/ui/secrets"
	"github.com/one337/murmel/internal/ui/weakref"
)

// passwordsHeightPx is the height of the dialog with the saved passwords:
// it does not grow once they are read.
const passwordsHeightPx = 560

// maskedText stands for a password that is not shown, however long.
const maskedText = "••••••"

// accountPasswords are the passwords kept for a saved connection; err says
// why they could not be read.
type accountPasswords struct {
	entry    settings.ServerEntry
	server   string // "" = none
	channels []secrets.ChannelPassword
	err      error
}

// passwordPage shows the passwords kept for the saved connections: they can
// be seen, changed and deleted, and channel passwords added. It is a dialog
// of its own, or a page of the Server Manager. It lives as long as that page,
// which it does not hold; the closures of its widgets reach it and its parts
// through weak pointers. Main loop only.
type passwordPage struct {
	c       *Controller
	self    weak.Pointer[passwordPage]
	toasts  weakref.Ref[*adw.ToastOverlay]
	scroll  *gtk.ScrolledWindow
	content *gtk.Box // the sections, or what is in their place
	// sections has one for each saved connection, once they are read.
	sections []*passwordSection
	// start is the account whose section shows first (hasStart).
	start    secrets.Key
	hasStart bool
	// changed hears of the passwords of an account once they are read and
	// whenever they change here (nil: nobody).
	changed func(a accountPasswords)
}

// passwordSection shows the passwords of one saved connection.
type passwordSection struct {
	accountPasswords
	group *adw.PreferencesGroup
	list  *gtk.ListBox
	rows  []*passwordRow // the server password first
	add   *adw.ButtonRow
}

// passwordRow shows the server password (server), or a channel password.
type passwordRow struct {
	server  bool
	p       secrets.ChannelPassword
	row     *adw.ActionRow
	warning *gtk.Image
	reveal  *gtk.Button
	shown   bool
	next    string // the password it is being changed to
}

// ShowSavedPasswords opens the dialog with the saved passwords.
func (c *Controller) ShowSavedPasswords() {
	dialog, _ := c.newPasswordDialog()
	dialog.Present(c.win)
}

func (c *Controller) newPasswordDialog() (*adw.Dialog, *passwordPage) {
	dialog := adw.NewDialog()
	dialog.SetTitle(i18n.Tr("Saved Passwords"))
	dialog.SetContentWidth(managerWidthPx)
	dialog.SetContentHeight(passwordsHeightPx)
	dialog.SetSizeRequest(managerMinWidthPx, managerMinHeightPx)
	toasts := adw.NewToastOverlay()
	page, p := c.newPasswordPage(toasts, newCloseButton(weakref.New(dialog)))
	nav := adw.NewNavigationView()
	nav.Add(page.NavigationPage)
	toasts.SetChild(nav)
	dialog.SetChild(toasts)
	p.load()
	return dialog, p
}

// newPasswordPage builds the page with start in its header bar; problems
// show in toasts. load fills it.
func (c *Controller) newPasswordPage(toasts *adw.ToastOverlay, start gtk.Widgetter) (dialogPage, *passwordPage) {
	about := adw.NewPreferencesGroup()
	about.SetDescription(i18n.Tr("Murmel sends the server password and the channel passwords of a connection to its server each time it connects. Whoever may edit the permissions of a channel there can see its password."))
	p := &passwordPage{c: c, toasts: weakref.New(toasts), content: gtk.NewBox(gtk.OrientationVertical, 18)}
	page := newDialogPage(i18n.Tr("Saved Passwords"), start, about, p.content)
	p.scroll = page.scroll
	p.self = weakref.Owned(page.NavigationPage, p)
	return page, p
}

// with returns a callback that runs fn with the page while it exists.
func (p *passwordPage) with(fn func(p *passwordPage)) func() {
	wp := p.self
	return func() {
		if p := wp.Value(); p != nil {
			fn(p)
		}
	}
}

// load reads the passwords and shows them. The keyring may ask to be
// unlocked first, once.
func (p *passwordPage) load() {
	entries := p.c.settings.Servers()
	if len(entries) == 0 {
		p.instead(i18n.Tr("No Saved Connections"), i18n.Tr("Passwords are saved together with a connection."), "")
		return
	}
	spinner := adw.NewSpinner()
	spinner.SetSizeRequest(32, 32)
	spinner.SetMarginTop(24)
	p.show(spinner)
	c, wp := p.c, p.self
	go func() {
		all, err := c.readPasswords(entries)
		glib.IdleAdd(func() bool {
			if p := wp.Value(); p != nil {
				p.loaded(all, err)
			}
			return false
		})
	}()
}

// readPasswords reads what is kept for entries. Without a keyring, or when
// the user does not unlock it, it stops at once: some keyrings would ask
// again each time. Not on the main loop.
func (c *Controller) readPasswords(entries []settings.ServerEntry) ([]accountPasswords, error) {
	if err := c.passwords.Unlock(); err != nil {
		return nil, err
	}
	var all []accountPasswords
	for _, e := range entries {
		a := accountPasswords{entry: e}
		a.server, a.err = c.passwords.Lookup(accountOf(e))
		if a.err == nil {
			a.channels, a.err = c.passwords.Channels(accountOf(e))
		}
		if a.err != nil {
			var fileErr *secrets.FileError
			if !errors.As(a.err, &fileErr) && secrets.KindOf(a.err) != secrets.Other {
				return nil, a.err
			}
			slog.Info("keyring: saved passwords not read", "err", a.err)
		}
		all = append(all, a)
	}
	c.keyringOpened()
	return all, nil
}

// show puts w in the place of what shows below the introduction.
func (p *passwordPage) show(w ...gtk.Widgetter) {
	for child := p.content.FirstChild(); child != nil; child = p.content.FirstChild() {
		p.content.Remove(child)
	}
	for _, w := range w {
		p.content.Append(w)
	}
}

// instead says why no passwords show; button reads them again ("" = none).
func (p *passwordPage) instead(title, text, button string) {
	status := adw.NewStatusPage()
	status.AddCSSClass("compact")
	status.SetTitle(title)
	status.SetDescription(text)
	if button != "" {
		b := gtk.NewButtonWithLabel(button)
		b.AddCSSClass("pill")
		b.SetHAlign(gtk.AlignCenter)
		b.ConnectClicked(p.with((*passwordPage).load))
		status.SetChild(b)
	}
	p.show(status)
}

// loaded shows the passwords read, or why there are none.
func (p *passwordPage) loaded(all []accountPasswords, err error) {
	if err != nil && !errors.Is(err, secrets.ErrNoKeyring) {
		slog.Info("keyring: saved passwords not read", "err", err)
	}
	switch {
	case secrets.KindOf(err) == secrets.Refused:
		p.instead(i18n.Tr("Keyring Locked"), i18n.Tr("Unlock it to see your saved passwords."), i18n.Tr("Unlock"))
		return
	case err != nil && secrets.KindOf(err) == secrets.Gone:
		p.instead(i18n.Tr("No Saved Passwords"), i18n.Tr("No keyring found, see Preferences"), "")
		return
	case err != nil:
		p.instead(i18n.Tr("Keyring error"), i18n.Tr("The saved passwords could not be read."), i18n.Tr("Retry"))
		return
	}
	p.sections = nil
	groups := make([]gtk.Widgetter, 0, len(all))
	for _, a := range all {
		s := p.newSection(a)
		p.sections = append(p.sections, s)
		groups = append(groups, s.group)
	}
	p.show(groups...)
	for _, s := range p.sections {
		p.tell(s)
		if p.hasStart && accountOf(s.entry) == p.start {
			p.startAt(s)
		}
	}
}

// tell hands the passwords of s to who wants to know them.
func (p *passwordPage) tell(s *passwordSection) {
	if p.changed != nil && s.err == nil {
		p.changed(s.accountPasswords)
	}
}

// startAt scrolls to s and puts the focus into it, once it has its place.
func (p *passwordPage) startAt(s *passwordSection) {
	scroll, content, group, list := weakref.New(p.scroll), weakref.New(p.content), weakref.New(s.group), weakref.New(s.list)
	p.scroll.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		scroll, ok1 := scroll.Get()
		content, ok2 := content.Get()
		group, ok3 := group.Get()
		list, ok4 := list.Get()
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return false
		}
		if group.Height() == 0 {
			return true
		}
		if bounds, ok := group.ComputeBounds(content.Parent()); ok {
			adj := scroll.VAdjustment()
			adj.SetValue(min(float64(bounds.Y()), adj.Upper()-adj.PageSize()))
		}
		list.ChildFocus(gtk.DirTabForward)
		return false
	})
}

func (p *passwordPage) newSection(a accountPasswords) *passwordSection {
	s := &passwordSection{accountPasswords: a, group: adw.NewPreferencesGroup(), list: gtk.NewListBox()}
	title, subtitle := rowTitles(a.entry)
	// The group takes both as markup; they are the user's text.
	s.group.SetTitle(glib.MarkupEscapeText(title))
	s.group.SetDescription(glib.MarkupEscapeText(subtitle))
	s.list.AddCSSClass("boxed-list")
	s.list.SetSelectionMode(gtk.SelectionNone)
	s.group.Add(s.list)
	if a.err != nil {
		row := adw.NewActionRow()
		row.SetTitle(unreadableTitle(a.err))
		row.AddPrefix(newWarning())
		s.list.Append(row)
		return s
	}
	s.add = adw.NewButtonRow()
	s.add.SetTitle(i18n.Tr("Add Channel Password"))
	s.add.SetStartIconName("list-add-symbolic")
	s.add.ConnectActivated(p.withSection(s, (*passwordPage).addChannel))
	s.list.Append(s.add)
	p.update(s)
	return s
}

func newWarning() *gtk.Image {
	w := gtk.NewImageFromIconName("dialog-warning-symbolic")
	w.AddCSSClass("warning")
	return w
}

// withSection is with for a section of the page.
func (p *passwordPage) withSection(s *passwordSection, fn func(p *passwordPage, s *passwordSection)) func() {
	wp, ws := p.self, weak.Make(s)
	return func() {
		if p, s := wp.Value(), ws.Value(); p != nil && s != nil {
			fn(p, s)
		}
	}
}

// withRow is with for a row of the page.
func (p *passwordPage) withRow(s *passwordSection, r *passwordRow, fn func(p *passwordPage, s *passwordSection, r *passwordRow)) func() {
	wr := weak.Make(r)
	return p.withSection(s, func(p *passwordPage, s *passwordSection) {
		if r := wr.Value(); r != nil {
			fn(p, s, r)
		}
	})
}

// update shows the passwords s has now: the rows of those it had stay, so
// that they keep the focus.
func (p *passwordPage) update(s *passwordSection) {
	list := make([]*passwordRow, 0, len(s.channels)+1)
	take := func(server bool, c secrets.ChannelPassword) {
		// The row of an edited password goes on with the new one.
		for _, is := range []func(r *passwordRow) bool{
			func(r *passwordRow) bool { return server || r.p.Password == c.Password },
			func(r *passwordRow) bool { return r.next == c.Password },
		} {
			for _, r := range s.rows {
				if r.server == server && is(r) && !slices.Contains(list, r) {
					r.p, r.next = c, ""
					list = append(list, r)
					return
				}
			}
		}
		r := p.newRow(s, server)
		r.p = c
		list = append(list, r)
	}
	if s.server != "" {
		take(true, secrets.ChannelPassword{Password: s.server})
	}
	for _, c := range s.channels {
		take(false, c)
	}

	left := -1 // the place of a row that had the focus and goes
	for i, r := range s.rows {
		if !slices.Contains(list, r) {
			if r.row.FocusChild() != nil || r.row.HasFocus() {
				left = i
			}
			s.list.Remove(r.row)
		}
	}
	for i, r := range list {
		if r.row.Parent() == nil {
			s.list.Insert(r.row, i)
		}
		p.refresh(s, r)
	}
	s.rows = list
	switch { // the row that took its place, or the button below
	case left >= 0 && left < len(list):
		list[left].row.GrabFocus()
	case left >= 0:
		s.add.GrabFocus()
	}
}

func (p *passwordPage) newRow(s *passwordSection, server bool) *passwordRow {
	r := &passwordRow{server: server, row: adw.NewActionRow(), warning: newWarning()}
	r.row.SetUseMarkup(false) // the texts are the user's
	r.row.SetTitleLines(0)
	r.row.SetSubtitleLines(0)
	r.row.SetActivatable(true)
	r.row.ConnectActivated(p.withRow(s, r, (*passwordPage).edit))

	button := func(icon string, fn func(p *passwordPage, s *passwordSection, r *passwordRow)) *gtk.Button {
		b := gtk.NewButtonFromIconName(icon)
		b.AddCSSClass("flat")
		b.SetVAlign(gtk.AlignCenter)
		b.ConnectClicked(p.withRow(s, r, fn))
		r.row.AddSuffix(b)
		return b
	}
	r.reveal = button("view-reveal-symbolic", func(p *passwordPage, s *passwordSection, r *passwordRow) {
		r.shown = !r.shown
		p.refresh(s, r)
	})
	button("user-trash-symbolic", (*passwordPage).delete).SetTooltipText(i18n.Tr("Delete password"))
	return r
}

// refresh shows the password of r, or that there is one, and where the
// server did not accept it.
func (p *passwordPage) refresh(s *passwordSection, r *passwordRow) {
	title, value, spoken := i18n.Tr("Server Password"), maskedText, i18n.Tr("Hidden")
	var refused []string
	if !r.server {
		title = channelTitle(r.p)
		refused = p.c.refusedIn(accountOf(s.entry), r.p)
	}
	icon, tip := "view-reveal-symbolic", i18n.Tr("Show password")
	if r.shown {
		value, spoken = r.p.Password, r.p.Password
		icon, tip = "view-conceal-symbolic", i18n.Tr("Hide password")
	}
	if len(refused) > 0 {
		// TRANSLATORS: Below a saved channel password; %s is one channel or
		// several.
		note := "\n" + fmt.Sprintf(i18n.Tr("No longer accepted in %s"), channelNames(refused))
		value += note
		spoken += note
	}
	// Also a hidden prefix would indent the row's texts.
	if on := r.warning.Parent() != nil; on != (len(refused) > 0) {
		if on {
			r.row.Remove(r.warning)
		} else {
			r.row.AddPrefix(r.warning)
		}
	}
	r.reveal.SetIconName(icon)
	r.reveal.SetTooltipText(tip)
	r.row.SetTitle(title)
	r.row.SetSubtitle(value)
	// Screen readers would spell the dots of the subtitle.
	r.row.ResetRelation(gtk.AccessibleRelationDescribedBy)
	r.row.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription}, []coreglib.Value{*coreglib.NewValue(spoken)})
}

// channelTitle is what a channel password is called: the user's note, or the
// channels it was entered for.
func channelTitle(p secrets.ChannelPassword) string {
	switch {
	case p.Note != "":
		return p.Note
	case len(p.Channels) == 0:
		return i18n.Tr("Channel Password")
	case len(p.Channels) == 1:
		// TRANSLATORS: Names a saved channel password; %s is a channel.
		return fmt.Sprintf(i18n.Tr("Channel %s"), p.Channels[0])
	}
	// TRANSLATORS: Names a saved channel password; %s is several channels.
	return fmt.Sprintf(i18n.Tr("Channels %s"), channelNames(p.Channels))
}

// channelNames lists names in a sentence.
func channelNames(names []string) string {
	last := len(names) - 1
	if last == 0 {
		return names[0]
	}
	// TRANSLATORS: A list of channels: %[1]s is all but the last one,
	// separated by commas.
	return fmt.Sprintf(i18n.Tr("%[1]s and %[2]s"), strings.Join(names[:last], ", "), names[last])
}

// serverName is what a connection is called in a sentence.
func serverName(e settings.ServerEntry) string {
	title, _ := rowTitles(e)
	return title
}

// edit asks for another password in the place of the one of r.
func (p *passwordPage) edit(s *passwordSection, r *passwordRow) {
	key, old := accountOf(s.entry), r.p
	if r.server {
		// TRANSLATORS: %s is a server.
		body := fmt.Sprintf(i18n.Tr("Murmel uses it the next time you connect to %s."), serverName(s.entry))
		prompt := newPasswordPrompt(i18n.Tr("Edit Server Password"), body, response{"save", i18n.Tr("_Save")})
		prompt.entry.SetText(old.Password)
		p.ask(prompt, s, func(p *passwordPage, s *passwordSection, password string) {
			if password == old.Password {
				return
			}
			c := p.c
			p.store(s, false, func() (func(a *accountPasswords), error) {
				return func(a *accountPasswords) { a.server = password }, c.passwords.Save(key, password)
			}, nil)
		})
		return
	}
	row, title := weak.Make(r), channelTitle(old)
	if len(old.Channels) == 0 {
		title = old.Note // none: the field is empty
	}
	prompt, note := channelPrompt(i18n.Tr("Edit Channel Password"), s.entry, response{"save", i18n.Tr("_Save")})
	prompt.entry.SetText(old.Password)
	note.SetText(title)
	p.ask(prompt, s, func(p *passwordPage, s *passwordSection, password string) {
		changed := old
		changed.Password = password
		switch text := strings.TrimSpace(note.Text()); text {
		case title:
		case "":
			if changed.Note == "" { // the channels showed
				changed.Channels = nil
			}
			changed.Note = ""
		default:
			changed.Note = text
		}
		if password == old.Password && changed.Note == old.Note && len(changed.Channels) == len(old.Channels) {
			return
		}
		if r := row.Value(); r != nil {
			r.next = password
		}
		p.changeChannels(s, false, func(list []secrets.ChannelPassword) []secrets.ChannelPassword {
			return secrets.ChangeChannel(list, old.Password, changed)
		}, nil)
	})
}

// addChannel asks for a channel password to keep for the connection of s.
func (p *passwordPage) addChannel(s *passwordSection) {
	prompt, note := channelPrompt(i18n.Tr("Add Channel Password"), s.entry, response{"add", i18n.Tr("_Add")})
	p.ask(prompt, s, func(p *passwordPage, s *passwordSection, password string) {
		added := secrets.ChannelPassword{Password: password, Note: strings.TrimSpace(note.Text())}
		p.changeChannels(s, false, func(list []secrets.ChannelPassword) []secrets.ChannelPassword {
			for _, o := range list {
				if strings.EqualFold(o.Password, password) { // it only gets the note
					if added.Note != "" {
						o.Note = added.Note
					}
					return secrets.ChangeChannel(list, o.Password, o)
				}
			}
			return append(list, added)
		}, nil)
	})
}

// channelPrompt asks for a channel password of the connection e and a note.
func channelPrompt(heading string, e settings.ServerEntry, accept response) (*passwordPrompt, *adw.EntryRow) {
	// TRANSLATORS: Below "Add Channel Password"; %s is a server.
	body := fmt.Sprintf(i18n.Tr("It applies to the whole server %s, wherever a channel has this password."), serverName(e))
	prompt := newPasswordPrompt(heading, body, accept)
	note := adw.NewEntryRow()
	note.SetTitle(i18n.Tr("Note (optional), e.g. the channel"))
	note.SetActivatesDefault(true)
	prompt.group.Add(note)
	return prompt, note
}

// ask shows prompt and runs fn with the password given.
func (p *passwordPage) ask(prompt *passwordPrompt, s *passwordSection, fn func(p *passwordPage, s *passwordSection, password string)) {
	entry := prompt.entry
	accepted := p.withSection(s, func(p *passwordPage, s *passwordSection) { fn(p, s, entry.Text()) })
	prompt.alert.ConnectResponse(func(answer string) {
		if answer != "cancel" {
			accepted()
		}
	})
	prompt.alert.Present(p.content)
	entry.GrabFocus()
}

// delete removes the password of r; the toast that says so offers Undo.
func (p *passwordPage) delete(s *passwordSection, r *passwordRow) {
	key, gone, c := accountOf(s.entry), r.p, p.c
	if r.server {
		p.store(s, true, func() (func(a *accountPasswords), error) {
			return func(a *accountPasswords) { a.server = "" }, c.passwords.Delete(key)
		}, func(p *passwordPage, s *passwordSection) {
			p.offerUndo(s, func(p *passwordPage, s *passwordSection) {
				p.store(s, false, func() (func(a *accountPasswords), error) {
					// One saved meanwhile stays.
					now, err := c.passwords.Lookup(key)
					if err == nil && now == "" {
						now, err = gone.Password, c.passwords.Save(key, gone.Password)
					}
					return func(a *accountPasswords) { a.server = now }, err
				}, nil)
			})
		})
		return
	}
	at := slices.IndexFunc(s.channels, func(o secrets.ChannelPassword) bool { return o.Password == gone.Password })
	p.changeChannels(s, true, func(list []secrets.ChannelPassword) []secrets.ChannelPassword {
		return secrets.RemoveChannel(list, gone.Password)
	}, func(p *passwordPage, s *passwordSection) {
		p.offerUndo(s, func(p *passwordPage, s *passwordSection) {
			p.changeChannels(s, false, func(list []secrets.ChannelPassword) []secrets.ChannelPassword {
				if slices.ContainsFunc(list, func(o secrets.ChannelPassword) bool { return strings.EqualFold(o.Password, gone.Password) }) {
					return secrets.MergeChannels(list, []secrets.ChannelPassword{gone})
				}
				return slices.Insert(slices.Clone(list), min(max(at, 0), len(list)), gone)
			}, nil)
		})
	})
}

func (p *passwordPage) offerUndo(s *passwordSection, undo func(p *passwordPage, s *passwordSection)) {
	toast := adw.NewToast(i18n.Tr("Password deleted"))
	toast.SetButtonLabel(i18n.Tr("Undo"))
	toast.ConnectButtonClicked(p.withSection(s, undo))
	p.toasts.Do(func(o *adw.ToastOverlay) { o.AddToast(toast) })
}

// changeChannels changes the channel passwords of the connection of s (see
// store).
func (p *passwordPage) changeChannels(s *passwordSection, removing bool, change func([]secrets.ChannelPassword) []secrets.ChannelPassword, done func(p *passwordPage, s *passwordSection)) {
	c, key := p.c, accountOf(s.entry)
	p.store(s, removing, func() (func(a *accountPasswords), error) {
		list, err := c.changeChannels(key, change)
		if err == nil {
			c.channelsKept(key, list)
		}
		return func(a *accountPasswords) { a.channels = list }, err
	}, done)
}

// store runs work, which changes the passwords of s, off the main loop;
// Murmel waits for it before it ends. Then the page shows what work
// returned, and done runs (nil: nothing more to do). A problem shows in the
// page, or in the window when the page is gone, and one the keyring refused
// can be tried again; the page then goes on showing what it did.
func (p *passwordPage) store(s *passwordSection, removing bool, work func() (func(a *accountPasswords), error), done func(p *passwordPage, s *passwordSection)) {
	c, wp, ws := p.c, p.self, weak.Make(s)
	c.remove(func() {
		apply, err := work()
		glib.IdleAdd(func() bool {
			p, s := wp.Value(), ws.Value()
			switch {
			case err != nil:
				slog.Info("keyring: saved passwords not changed", "err", err)
				text := passwordProblem(err, removing)
				if text == "" { // the keyring is gone since the page was opened
					text = i18n.Tr("Password not saved: no keyring")
				}
				if p == nil || s == nil {
					c.appBus.Emit(bus.PasswordProblem{Text: text})
					return false
				}
				toast := adw.NewToast(text)
				if saveRetryable(err) {
					ui.OfferRetry(toast, p.withSection(s, func(p *passwordPage, s *passwordSection) { p.store(s, removing, work, done) }))
				}
				p.toasts.Do(func(o *adw.ToastOverlay) { o.AddToast(toast) })
			case p != nil && s != nil:
				apply(&s.accountPasswords)
				p.update(s)
				p.tell(s)
				if done != nil {
					done(p, s)
				}
			}
			return false
		})
	})
}
