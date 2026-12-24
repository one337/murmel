package admin

import (
	"bytes"
	"crypto/sha1" //nolint:gosec // see hasDescription
	"fmt"
	"slices"
	"weak"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/ui/closeguard"
	"github.com/one337/murmel/internal/ui/weakref"
)

// Pages of the channel editor (ShowChannelEditor's page argument).
const (
	PageGeneral     = "general"
	PageDescription = "description"
	PageGroups      = "groups"
	PagePermissions = "permissions"
)

const (
	editorWidth  = 880
	editorHeight = 640
	formWidth    = 600 // pages with a plain form stay this narrow
	// switcherWidth is the width the header needs to show every page
	// title beside Cancel and Save, in the longest translation (German).
	switcherWidth = 800
	// The dialog's minimum size: it fits the narrowest window.
	dialogMinWidth  = 360
	dialogMinHeight = 294
	maxPosition     = 10000
	maxUsersCap     = 10000
)

// channelEditor is the "Edit Channel" dialog: one page per aspect of the
// channel, saved together. The channel's ACL (password, groups,
// permissions) is fetched when the dialog opens. It lives as long as the
// dialog (weakref.Owned); the closures of its widgets reach it through a
// weak pointer, and it holds the dialog itself only weakly.
type channelEditor struct {
	self weak.Pointer[channelEditor]
	b    *bus.Bus
	// info is the channel as loaded.
	info bus.ChannelInfo
	tie  *serverTie

	dialog  weakref.Ref[*adw.Dialog]
	stack   *adw.ViewStack
	saveBtn *gtk.Button

	// General page
	name        *adw.EntryRow
	position    *adw.SpinRow
	maxUsers    *adw.SpinRow
	password    *adw.PasswordEntryRow
	accessGroup *adw.PreferencesGroup
	// pwHint says below the password that it still lets others listen
	// in (Murmel's oldest password form), with a button that has saving
	// rewrite it in the form that keeps them out (protectPW); pwDone then
	// says so in its place.
	pwHint    *adw.ActionRow
	pwProtect *gtk.Button
	pwDone    *gtk.Label
	protectPW bool
	// pwAdmins says that those who may change the permissions need no
	// password. pwNote says in a channel without a password that a rule
	// closes it anyway, or that a password's rule does not work; pwShow
	// leads to the rule at noteRule.
	pwAdmins *adw.ActionRow
	pwNote   *adw.ActionRow
	pwIcon   *gtk.Image
	pwShow   *gtk.Button
	noteRule int

	// Description page; desc is nil until the description is known.
	desc     *descEditor
	narrow   bool // the dialog is in its narrow form
	descPage *gtk.Box
	descWait *adw.Spinner // shown until the description is known

	// acl is nil until the server sent it (or refused: aclDenied).
	acl       *bus.ACLFetched
	aclDenied bool
	origPW    string
	// checking: saving waits for the server's current ACL, to compare it
	// with acl before writing (see save). conflict is the question shown
	// when it was changed elsewhere meanwhile.
	checking bool
	conflict *adw.AlertDialog
	// discard is the question before closing with unsaved changes (see
	// askDiscard); settled learns whether the dialog closed in the end
	// (the window waits for it when quitting).
	discard *adw.AlertDialog
	settled func(closed bool)
	// The general page's values as loaded: unsaved compares with them.
	loadedPosition int32
	loadedMaxUsers uint32

	// Groups and Permissions pages work on one copy of the ACL.
	work   *aclWork
	groups *groupsPage
	perms  *permsPage
	// parents are the parent channels still to be asked for their rules
	// (askParents).
	parents    []uint32
	groupsBox  *gtk.Box
	permsBox   *gtk.Box
	registered []bus.RegisteredUserInfo
}

// ShowChannelEditor opens the editor for info's channel on page (one of the
// Page constants; "" = general). Called on the main loop.
func ShowChannelEditor(parent gtk.Widgetter, b *bus.Bus, info bus.ChannelInfo, page string) {
	e, dialog := newChannelEditor(b, info, page)
	dialog.Present(parent)
	e.name.GrabFocus()
}

// newChannelEditor builds the editor and its dialog (not yet shown).
func newChannelEditor(b *bus.Bus, info bus.ChannelInfo, page string) (*channelEditor, *adw.Dialog) {
	e := &channelEditor{b: b, info: info}

	e.stack = adw.NewViewStack()
	// TRANSLATORS: Tab of the channel dialog. In narrow windows the four tabs
	// share one row at the bottom: one short word if possible.
	e.addPage(PageGeneral, i18n.Tr("General"), "document-properties-symbolic", e.generalPage(), formWidth)
	e.descPage = gtk.NewBox(gtk.OrientationVertical, 0)
	// TRANSLATORS: Tab of the channel dialog. In narrow windows the four tabs
	// share one row at the bottom: one short word if possible.
	e.stack.AddTitledWithIcon(e.descPage, PageDescription, i18n.Tr("Description"), "format-justify-left-symbolic")
	e.groupsBox = pageBox()
	e.groupsBox.Append(loadingLabel())
	// TRANSLATORS: Tab of the channel dialog. In narrow windows the four tabs
	// share one row at the bottom: one short word if possible.
	e.addPage(PageGroups, i18n.Tr("Groups"), "system-users-symbolic", e.groupsBox, formWidth)
	e.permsBox = pageBox()
	e.permsBox.Append(loadingLabel())
	// TRANSLATORS: Tab of the channel dialog. In narrow windows the four tabs
	// share one row at the bottom: one short word if possible.
	e.addPage(PagePermissions, i18n.Tr("Permissions"), "security-high-symbolic", e.permsBox, formWidth)

	e.saveBtn = gtk.NewButtonWithLabel(i18n.Tr("Save"))
	e.saveBtn.AddCSSClass("suggested-action")
	cancelBtn := gtk.NewButtonWithLabel(i18n.Tr("Cancel"))
	// Narrow, Cancel is an icon so that the title fits.
	cancelIcon := gtk.NewButtonFromIconName("window-close-symbolic")
	cancelIcon.SetTooltipText(i18n.Tr("Cancel"))
	cancelIcon.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		[]coreglib.Value{*coreglib.NewValue(i18n.Tr("Cancel"))})
	cancelIcon.SetVisible(false)

	switcher := adw.NewViewSwitcher()
	switcher.SetStack(e.stack)
	switcher.SetPolicy(adw.ViewSwitcherPolicyWide)

	hdr := adw.NewHeaderBar()
	hdr.SetShowEndTitleButtons(false)
	hdr.SetShowStartTitleButtons(false)
	hdr.PackStart(cancelBtn)
	hdr.PackStart(cancelIcon)
	hdr.PackEnd(e.saveBtn)
	hdr.SetTitleWidget(switcher)

	// Narrow, the pages switch at the bottom and the header names the
	// dialog and the channel.
	bar := adw.NewViewSwitcherBar()
	bar.SetStack(e.stack)
	narrowTitle := adw.NewWindowTitle(i18n.Tr("Edit Channel"), info.Name)

	toolbar := adw.NewToolbarView()
	toolbar.AddTopBar(hdr)
	toolbar.AddBottomBar(bar)
	toolbar.SetContent(e.stack)

	dialog := adw.NewDialog()
	dialog.SetTitle(fmt.Sprintf(i18n.Tr("Edit Channel %s"), info.Name))
	dialog.SetContentWidth(editorWidth)
	dialog.SetContentHeight(editorHeight)
	dialog.SetChild(toolbar)
	e.dialog = weakref.New(dialog)
	e.self = weakref.Owned(dialog, e)
	narrow := adw.NewBreakpoint(adw.NewBreakpointConditionLength(
		adw.BreakpointConditionMaxWidth, switcherWidth, adw.LengthUnitSp))
	narrow.AddSetter(bar, "reveal", true)
	narrow.AddSetter(hdr, "title-widget", narrowTitle)
	narrow.AddSetter(cancelBtn, "visible", false)
	narrow.AddSetter(cancelIcon, "visible", true)
	narrow.ConnectApply(e.on(func(e *channelEditor) { e.setNarrow(true) }))
	narrow.ConnectUnapply(e.on(func(e *channelEditor) { e.setNarrow(false) }))
	dialog.AddBreakpoint(narrow)
	// Breakpoints need a minimum size; the narrowest window fits it.
	dialog.SetSizeRequest(dialogMinWidth, dialogMinHeight)

	if page != "" && e.stack.ChildByName(page) != nil {
		e.stack.SetVisibleChildName(page)
	}

	e.tie = tieToServer(dialog, toolbar, b, &e.info, tieTexts{
		offline: i18n.Tr("Not connected. Saving works again once the connection is back."),
		// TRANSLATORS: %s is the name of a saved connection or a server address.
		elsewhere: i18n.Tr("You are now connected to another server. This channel belongs to “%s”."),
	}, e.on((*channelEditor).tieChanged))
	subscribeWhileOpen(dialog, b, func(ev bus.ACLFetched) {
		switch {
		case ev.ChannelID != info.ID || !e.tie.here():
		case e.acl == nil:
			e.acl = &ev
			e.aclLoaded()
		case e.checking:
			e.checked(&ev)
		}
	})
	subscribeWhileOpen(dialog, b, func(ev bus.ACLFetched) { e.parentACL(&ev) })
	subscribeWhileOpen(dialog, b, func(ev bus.PermissionDenied) {
		switch {
		case !e.tie.here():
		case e.acl == nil && !e.aclDenied:
			e.aclDenied = true
			e.aclLoaded()
		case e.checking:
			// The server no longer shows the ACL: saving goes ahead,
			// and the server decides about the write as before.
			e.checking = false
			e.saveBtn.SetSensitive(true)
			e.commit()
		}
	})

	// Closing with changes that are not saved asks first, whichever way:
	// Cancel, Escape, closing the window or quitting (closeguard).
	dialog.SetCanClose(false)
	dialog.ConnectCloseAttempt(e.on(func(e *channelEditor) { e.askDiscard(nil) }))
	ws := e.self
	closeguard.Set(dialog, closeguard.Guard{
		Unsaved: func() bool {
			e := ws.Value()
			return e != nil && e.unsaved()
		},
		Ask: func(done func(bool)) {
			if e := ws.Value(); e != nil {
				e.askDiscard(done)
			} else {
				done(true)
			}
		},
	})
	closeDialog := e.on(func(e *channelEditor) { e.dialog.Do(func(d *adw.Dialog) { d.Close() }) })
	cancelBtn.ConnectClicked(closeDialog)
	cancelIcon.ConnectClicked(closeDialog)
	e.saveBtn.ConnectClicked(e.on((*channelEditor).save))
	e.pwProtect.ConnectClicked(e.on((*channelEditor).protectListening))
	e.pwShow.ConnectClicked(e.on(func(e *channelEditor) {
		e.stack.SetVisibleChildName(PagePermissions)
		if e.perms != nil {
			e.perms.showRule(e.noteRule)
		}
	}))
	// The pages are built before e.self is set: their signals that need the
	// editor are connected here.
	e.name.ConnectChanged(e.on(func(e *channelEditor) { e.name.RemoveCSSClass("error") }))
	// The permission notes follow the password: it adds rules of its own.
	e.password.ConnectChanged(e.on(func(e *channelEditor) {
		if e.perms != nil {
			e.perms.passwordChanged()
		}
		e.updateAccess()
	}))

	subscribeWhileOpen(dialog, b, func(ev bus.ChannelUpdated) {
		if ev.Channel.ID == info.ID && e.tie.here() && !ev.Channel.DescriptionPending && e.desc == nil {
			e.loadDescription(ev.Channel.Description)
		}
	})
	e.showDescription()

	// The server's user list (if permitted) offers more users to add.
	subscribeWhileOpen(dialog, b, func(ev bus.UserListFetched) {
		if !e.tie.here() {
			return
		}
		e.registered = ev.Users
		if e.work != nil {
			for _, u := range ev.Users {
				if u.UserID != 0 && u.Name != "" {
					e.work.users[u.UserID] = u.Name
				}
			}
		}
	})

	b.Emit(bus.ACLRequested{ChannelRef: info.Ref()})
	b.Emit(bus.UserListRequested{ConnRef: e.tie.conn})
	return e, dialog
}

// tieChanged follows the connection: without the server or the channel
// nothing can be saved, and a question about saving is over. Back again,
// what was not answered is asked for again.
func (e *channelEditor) tieChanged() {
	here := e.tie.here()
	e.saveBtn.SetSensitive(here)
	if e.discard != nil {
		e.discard.SetResponseEnabled("save", here)
	}
	if e.checking {
		e.checking = false
		e.settle(false)
	}
	if !here {
		if q := e.conflict; q != nil {
			q.ForceClose()
		}
		return
	}
	if e.desc == nil {
		e.b.Emit(bus.ChannelDescriptionRequested{ChannelRef: e.info.Ref()})
	}
	if e.acl == nil && !e.aclDenied {
		e.b.Emit(bus.ACLRequested{ChannelRef: e.info.Ref()})
	} else {
		e.askNextParent()
	}
}

// on returns a callback that runs fn with the editor while it exists.
func (e *channelEditor) on(fn func(e *channelEditor)) func() {
	ws := e.self
	return func() {
		if e := ws.Value(); e != nil {
			fn(e)
		}
	}
}

// setNarrow follows the dialog's narrow form.
func (e *channelEditor) setNarrow(on bool) {
	e.narrow = on
	if e.desc != nil {
		e.desc.setNarrow(on)
	}
	if e.perms != nil {
		e.perms.setNarrow(on)
	}
}

// showDescription shows info's description, which may still have to be
// fetched (only its hash known).
func (e *channelEditor) showDescription() {
	if e.desc != nil {
		e.descPage.Remove(e.desc.root)
		e.desc = nil
	}
	if !e.info.DescriptionPending {
		e.loadDescription(e.info.Description)
		return
	}
	if e.descWait == nil {
		e.descWait = adw.NewSpinner()
		e.descWait.SetVExpand(true)
		e.descPage.Append(e.descWait)
	}
	e.b.Emit(bus.ChannelDescriptionRequested{ChannelRef: e.info.Ref()})
}

func (e *channelEditor) loadDescription(html string) {
	if e.descWait != nil {
		e.descPage.Remove(e.descWait)
		e.descWait = nil
	}
	e.info.Description, e.info.DescriptionPending = html, false
	st := e.b.State()
	limit := st.MaxImageMessageLength
	e.desc = newDescEditor(html, limit)
	e.desc.setNarrow(e.narrow)
	e.desc.root.SetVExpand(true)
	e.descPage.Append(e.desc.root)
}

// addPage puts content (scrollable, at most width wide) on the stack.
func (e *channelEditor) addPage(name, title, icon string, content gtk.Widgetter, width int) {
	clamp := adw.NewClamp()
	clamp.SetMaximumSize(width)
	clamp.SetChild(content)
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetChild(clamp)
	e.stack.AddTitledWithIcon(scroll, name, title, icon)
}

func pageBox() *gtk.Box {
	box := gtk.NewBox(gtk.OrientationVertical, 18)
	box.SetMarginTop(18)
	box.SetMarginBottom(24)
	box.SetMarginStart(12)
	box.SetMarginEnd(12)
	return box
}

// --- General ---------------------------------------------------------------

func (e *channelEditor) generalPage() gtk.Widgetter {
	e.name = adw.NewEntryRow()
	e.name.SetTitle(i18n.Tr("Name"))
	e.name.SetText(e.info.Name)

	e.position = adw.NewSpinRowWithRange(-maxPosition, maxPosition, 1)
	e.position.SetTitle(i18n.Tr("Position"))
	e.position.SetSubtitle(i18n.Tr("Order among sibling channels: lower numbers come first"))
	e.position.SetValue(float64(e.info.Position))
	e.loadedPosition = int32(e.position.Value())

	e.maxUsers = adw.NewSpinRowWithRange(0, maxUsersCap, 1)
	e.maxUsers.SetTitle(i18n.Tr("Maximum Users"))
	e.maxUsers.SetSubtitle(i18n.Tr("0 = no limit beyond the server's own"))
	e.maxUsers.SetValue(float64(e.info.MaxUsers))
	e.loadedMaxUsers = uint32(e.maxUsers.Value())

	props := adw.NewPreferencesGroup()
	props.Add(e.name)
	props.Add(e.position)
	props.Add(e.maxUsers)
	if e.info.Temporary {
		tmp := adw.NewActionRow()
		tmp.SetTitle(i18n.Tr("Temporary"))
		tmp.SetSubtitle(i18n.Tr("Removed automatically when the last user leaves"))
		props.Add(tmp)
	}

	e.password = adw.NewPasswordEntryRow()
	e.password.SetTitle(i18n.Tr("Password"))
	e.password.SetSensitive(false) // until the ACL is known

	access := adw.NewPreferencesGroup()
	access.SetTitle(i18n.Tr("Access"))
	access.SetDescription(i18n.Tr("Loading the channel's permissions…"))
	access.Add(e.password)
	e.pwHint = adw.NewActionRow()
	e.pwHint.SetTitle(i18n.Tr("Listening in"))
	e.pwHint.SetSubtitle(i18n.Tr("Possible without this password"))
	warning := gtk.NewImageFromIconName("dialog-warning-symbolic")
	warning.AddCSSClass("warning")
	e.pwHint.AddPrefix(warning)
	// TRANSLATORS: Button: also keep users without the channel password from listening in.
	e.pwProtect = gtk.NewButtonWithLabel(i18n.Tr("Protect"))
	e.pwProtect.SetVAlign(gtk.AlignCenter)
	e.pwProtect.SetTooltipText(i18n.Tr("Also keep users without the password from listening in"))
	e.pwHint.AddSuffix(e.pwProtect)
	e.pwHint.SetVisible(false)
	access.Add(e.pwHint)
	e.pwAdmins = adw.NewActionRow()
	e.pwAdmins.SetTitle(i18n.Tr("Those who may change this channel's permissions"))
	e.pwAdmins.AddPrefix(gtk.NewImageFromIconName("dialog-information-symbolic"))
	e.pwAdmins.SetVisible(false)
	access.Add(e.pwAdmins)
	e.pwNote = adw.NewActionRow()
	e.pwIcon = gtk.NewImageFromIconName("dialog-warning-symbolic")
	e.pwNote.AddPrefix(e.pwIcon)
	// TRANSLATORS: Button: goes to the rule in question on the Permissions page.
	e.pwShow = gtk.NewButtonWithLabel(i18n.Tr("Show"))
	e.pwShow.SetVAlign(gtk.AlignCenter)
	e.pwNote.AddSuffix(e.pwShow)
	e.pwNote.SetVisible(false)
	access.Add(e.pwNote)
	e.pwDone = gtk.NewLabel(i18n.Tr("Listening in will be protected too when you save."))
	e.pwDone.SetWrap(true)
	e.pwDone.SetXAlign(0)
	e.pwDone.SetMarginTop(6)
	e.pwDone.AddCSSClass("caption")
	e.pwDone.AddCSSClass("dimmed")
	e.pwDone.SetVisible(false)
	access.Add(e.pwDone)
	e.accessGroup = access

	box := pageBox()
	box.Append(props)
	box.Append(access)
	return box
}

// aclLoaded enables what depends on the ACL (or explains why not).
func (e *channelEditor) aclLoaded() {
	clearBox(e.groupsBox)
	clearBox(e.permsBox)
	if e.acl == nil {
		e.accessGroup.SetDescription(i18n.Tr("You may not view this channel's permissions, so its password cannot be changed here."))
		for _, box := range []*gtk.Box{e.groupsBox, e.permsBox} {
			msg := gtk.NewLabel(i18n.Tr("You do not have permission to view this channel's groups and permissions."))
			msg.AddCSSClass("dimmed")
			msg.SetWrap(true)
			box.Append(msg)
		}
		return
	}
	e.work = newACLWork(e.acl, userCatalog(e.acl, e.b.State().Users, e.registered))
	// The hints follow this ACL (also after a reload).
	e.protectPW = false
	e.pwDone.SetVisible(false)
	e.groups = newGroupsPage(e.work, e.groupsBox)
	e.origPW = channelPassword(e.acl.Rules)
	e.perms = newPermsPage(e.work, e.permsBox, e.info.ID == 0, e.b.State().ChannelListeners, e.narrow)
	ws := e.self
	e.perms.saved = func() ([]bus.ACLRuleInfo, []int) {
		if e := ws.Value(); e != nil {
			rules, at, _ := e.rulesToSave()
			return rules, at
		}
		return nil, nil
	}
	e.perms.changed = e.on((*channelEditor).updateAccess)
	e.perms.changePassword = e.on(func(e *channelEditor) {
		e.stack.SetVisibleChildName(PageGeneral)
		e.password.GrabFocus()
	})
	e.password.SetText(e.origPW)
	e.password.SetSensitive(true)
	e.updateAccess()
	e.askParents()
}

// updateAccess says below the password what it keeps others from, as
// saving would leave the channel.
func (e *channelEditor) updateAccess() {
	if e.work == nil {
		return
	}
	rules, at, _ := e.rulesToSave()
	a := accessOf(rules)
	const traverse = int(gumble.PermissionTraverse)
	var text string
	switch {
	case !a.password || a.denied&traverse != 0:
		text = i18n.Tr("Those who do not know the password cannot enter the channel, listen in or reach its sub-channels. If they are moved into it anyway, they cannot speak, whisper or write there.")
	case a.denied&voicePerms == voicePerms:
		text = i18n.Tr("Those who do not know the password cannot enter the channel. Its sub-channels stay within reach. If they are moved into it anyway, they cannot speak, whisper or write there.")
	case a.denied&voicePerms == 0:
		text = i18n.Tr("Those who do not know the password cannot enter the channel. Its sub-channels stay within reach. If they are moved into it anyway, they can speak and write there.")
	default:
		text = i18n.Tr("Those who do not know the password cannot enter the channel.")
	}
	e.accessGroup.SetDescription(text + " " + i18n.Tr("Leave it empty for a channel without a password."))

	listen := !e.protectPW && e.b.State().ChannelListeners && listenUnprotected(rules)
	e.pwHint.SetVisible(listen)
	switch {
	case listen:
		e.describePassword(i18n.Tr("Listening in is possible without this password."))
	case !e.protectPW:
		e.password.ResetProperty(gtk.AccessiblePropertyDescription)
	}

	e.pwAdmins.SetVisible(a.password)
	if a.denied&int(gumble.PermissionSpeak) != 0 {
		// TRANSLATORS: Subtitle of "Those who may change this channel's permissions".
		e.pwAdmins.SetSubtitle(i18n.Tr("can enter without the password, but cannot speak there at first"))
	} else {
		// TRANSLATORS: Subtitle of "Those who may change this channel's permissions".
		e.pwAdmins.SetSubtitle(i18n.Tr("can enter without the password"))
	}

	icon := "dialog-warning-symbolic"
	switch a.kind {
	case accessClosed:
		icon = "dialog-information-symbolic"
		e.pwNote.SetTitle(i18n.Tr("No password set, but the channel is closed anyway"))
		// TRANSLATORS: "Permissions" is the name of the page (tab) in the same dialog, "Enter" the permission.
		e.pwNote.SetSubtitle(i18n.Tr("A rule on the Permissions page denies Enter to @all"))
	case accessUseless:
		e.pwNote.SetTitle(i18n.Tr("There is a password rule, but it has no effect"))
		// TRANSLATORS: "Permissions" is the name of the page (tab) in the same dialog.
		e.pwNote.SetSubtitle(i18n.Tr("A later rule on the Permissions page closes the channel to everyone, even with the password"))
	case accessOpen:
		e.pwNote.SetTitle(i18n.Tr("There is a password rule, but nothing is closed"))
		// TRANSLATORS: "Permissions" is the name of the page (tab) in the same dialog.
		e.pwNote.SetSubtitle(i18n.Tr("The rule that closes the channel to everyone else is missing on the Permissions page"))
	}
	e.pwNote.SetVisible(a.kind != accessOK)
	if a.kind != accessOK {
		e.pwIcon.SetFromIconName(icon)
		if a.kind == accessClosed {
			e.pwIcon.RemoveCSSClass("warning")
		} else {
			e.pwIcon.AddCSSClass("warning")
		}
		e.noteRule = a.rule
		if at != nil {
			e.noteRule = slices.Index(at, a.rule)
		}
	}
}

// parentAskDelayMs is the pause before each request to a parent channel.
const parentAskDelayMs = 1000

// askParents asks, one after the other, for the rules of the parent
// channels to learn which one an inherited password belongs to. The server
// drops requests of these kinds that follow each other faster than about
// one a second after a few; waiting before each leaves room for saving.
func (e *channelEditor) askParents() {
	e.parents = nil
	if e.acl.Inherits && len(e.perms.inherited) > 0 {
		e.parents = parentsToAsk(e.b.State(), e.info.ID)
	}
	e.askNextParent()
}

func (e *channelEditor) askNextParent() {
	if len(e.parents) == 0 {
		return
	}
	ws := e.self
	id := e.parents[0]
	coreglib.TimeoutAdd(parentAskDelayMs, func() bool {
		if e := ws.Value(); e != nil && len(e.parents) > 0 && e.parents[0] == id {
			e.b.Emit(bus.ACLRequested{ChannelRef: e.b.State().Channels[id].Ref()})
		}
		return false
	})
}

// parentACL looks for the inherited password's rules in the ACL of the
// parent channel asked for.
func (e *channelEditor) parentACL(acl *bus.ACLFetched) {
	if len(e.parents) == 0 || e.parents[0] != acl.ChannelID || e.perms == nil {
		return
	}
	e.parents = e.parents[1:]
	for i := range e.perms.inherited {
		if definesInherited(acl, e.work.inheritedRules[i]) {
			e.parents = nil
			e.perms.showOrigin(e.b.State().Channels[acl.ChannelID].Name)
			return
		}
	}
	if !acl.Inherits {
		e.parents = nil
	}
	e.askNextParent()
}

// protectListening has saving rewrite the password in the form that
// keeps users without it from listening in, and says so.
func (e *channelEditor) protectListening() {
	e.protectPW = true
	if e.perms != nil {
		e.perms.updateHints()
	}
	e.updateAccess()
	e.pwDone.SetVisible(true)
	e.describePassword(e.pwDone.Label())
	// The button is gone: the focus goes to the password, whose
	// description screen readers now read.
	e.password.GrabFocus()
}

// describePassword gives the password field text as its description for
// screen readers.
func (e *channelEditor) describePassword(text string) {
	e.password.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription},
		[]coreglib.Value{*coreglib.NewValue(text)})
}

// --- Save ------------------------------------------------------------------

// save checks the input and saves. When saving writes the ACL, which
// replaces all of the channel's rules and groups on the server, it first
// fetches the ACL again: if someone changed it since the dialog opened,
// the user decides (see checked). The rest of what the user changed is
// compared the same way with what the server reported since.
func (e *channelEditor) save() {
	if !e.reachable() {
		e.settle(false)
		return
	}
	if e.name.Text() == "" {
		e.name.AddCSSClass("error")
		e.stack.SetVisibleChildName(PageGeneral)
		e.name.GrabFocus()
		e.settle(false)
		return
	}
	if e.desc != nil && e.desc.Changed() && e.desc.TooLong() {
		e.stack.SetVisibleChildName(PageDescription)
		e.settle(false)
		return
	}
	if now := e.b.State().Channels[e.info.ID]; e.changedElsewhere(now) {
		e.askConflict(i18n.Tr("The Channel Was Changed Elsewhere Meanwhile"),
			i18n.Tr("“Reload” shows the new state and discards your changes to the name, position, maximum number of users and description. “Save Anyway” replaces the new state with yours."),
			(*channelEditor).checkACL, func(e *channelEditor) { e.reload(now) })
		return
	}
	e.checkACL()
}

// reachable reports whether the server still has the channel, also when it
// or the connection went just now and the banner does not show it yet.
func (e *channelEditor) reachable() bool {
	return e.tie.here() && e.info.Ref().Known(e.b.State())
}

// checkACL goes on saving: with the ACL's comparison if it is written.
func (e *channelEditor) checkACL() {
	if !e.writesACL() {
		e.commit()
		return
	}
	e.checking = true
	e.saveBtn.SetSensitive(false)
	e.b.Emit(bus.ACLRequested{ChannelRef: e.info.Ref()})
}

// changedElsewhere reports whether something the user changed is no longer
// on the server as it was loaded: saving would undo somebody else's change.
func (e *channelEditor) changedElsewhere(now bus.ChannelInfo) bool {
	return e.name.Text() != e.info.Name && now.Name != e.info.Name ||
		int32(e.position.Value()) != e.loadedPosition && now.Position != e.info.Position ||
		uint32(e.maxUsers.Value()) != e.loadedMaxUsers && now.MaxUsers != e.info.MaxUsers ||
		e.desc != nil && e.desc.Changed() && !hasDescription(now, e.info.Description)
}

// hasDescription reports whether ch's description is html, also while only
// its hash is known.
func hasDescription(ch bus.ChannelInfo, html string) bool {
	if ch.DescriptionPending {
		sum := sha1.Sum([]byte(html)) //nolint:gosec // the protocol's hash, no secret
		return bytes.Equal(sum[:], ch.DescriptionHash)
	}
	return ch.Description == html
}

// reload shows the channel as it is now, except for its permissions.
func (e *channelEditor) reload(now bus.ChannelInfo) {
	e.info = now
	e.name.SetText(now.Name)
	e.position.SetValue(float64(now.Position))
	e.loadedPosition = int32(e.position.Value())
	e.maxUsers.SetValue(float64(now.MaxUsers))
	e.loadedMaxUsers = uint32(e.maxUsers.Value())
	e.showDescription()
}

// writesACL reports whether saving writes the ACL.
func (e *channelEditor) writesACL() bool {
	if e.work == nil {
		return false
	}
	_, _, rewrite := e.rulesToSave()
	return e.work.dirty || rewrite
}

// checked continues a save with the ACL the server has now: unchanged
// since the dialog opened, it saves; otherwise it asks whether to save
// anyway, reload (discarding the changes to the permissions) or keep
// editing (which only closes the question).
func (e *channelEditor) checked(now *bus.ACLFetched) {
	e.checking = false
	e.saveBtn.SetSensitive(true)
	if !aclChanged(e.acl, now) {
		e.commit()
		return
	}
	e.askConflict(i18n.Tr("The Permissions Were Changed Elsewhere Meanwhile"),
		i18n.Tr("“Reload” shows the new state and discards your changes to the permissions. “Save Anyway” replaces the new state with yours."),
		(*channelEditor).commit, func(e *channelEditor) {
			e.acl = now
			e.aclLoaded()
		})
}

// askConflict asks what to do about changes made elsewhere meanwhile.
func (e *channelEditor) askConflict(title, text string, save, reload func(e *channelEditor)) {
	q := adw.NewAlertDialog(title, text)
	// TRANSLATORS: Button of the question when saving what someone else changed meanwhile: back to the dialog, nothing saved.
	q.AddResponse("keep", i18n.Tr("_Keep Editing"))
	// TRANSLATORS: Button of the same question: show the state as it is now on the server.
	q.AddResponse("reload", i18n.Tr("_Reload"))
	// TRANSLATORS: Button of the same question: replace the other changes with yours.
	q.AddResponse("save", i18n.Tr("_Save Anyway"))
	q.SetResponseAppearance("save", adw.ResponseDestructive)
	q.SetDefaultResponse("keep")
	q.SetCloseResponse("keep")
	q.ConnectResponse(e.onResponse(func(e *channelEditor, response string) {
		e.conflict = nil
		switch response {
		case "save":
			save(e)
		case "reload":
			reload(e)
			e.settle(false)
		default:
			e.settle(false)
		}
	}))
	e.conflict = q
	e.dialog.Do(func(d *adw.Dialog) { q.Present(d) })
}

// onResponse is on for a callback with an argument.
func (e *channelEditor) onResponse(fn func(e *channelEditor, response string)) func(string) {
	ws := e.self
	return func(response string) {
		if e := ws.Value(); e != nil {
			fn(e, response)
		}
	}
}

// commit sends what changed and closes the dialog.
func (e *channelEditor) commit() {
	if !e.reachable() {
		e.settle(false)
		return
	}
	name := e.name.Text()
	edit := bus.ChannelEditRequested{ChannelRef: e.info.Ref()}
	changed := false
	if name != e.info.Name {
		edit.Name, changed = &name, true
	}
	if pos := int32(e.position.Value()); pos != e.info.Position {
		edit.Position, changed = &pos, true
	}
	if mu := uint32(e.maxUsers.Value()); mu != e.info.MaxUsers {
		edit.MaxUsers, changed = &mu, true
	}
	if e.desc != nil && e.desc.Changed() {
		html := e.desc.HTML()
		edit.Description, changed = &html, true
	}
	if changed {
		e.b.Emit(edit)
	}

	if w := e.work; w != nil {
		if rules, _, rewrite := e.rulesToSave(); w.dirty || rewrite {
			e.b.Emit(bus.ACLSaveRequested{
				ChannelRef: e.info.Ref(),
				Inherits:   w.inherits,
				Groups:     ownGroups(w.groups),
				Rules:      rules,
			})
		}
	}
	e.dialog.Do(func(d *adw.Dialog) { d.ForceClose() })
	e.settle(true)
}

// unsaved reports whether closing now would lose changes: whatever
// saving would send. The general page compares with the values as loaded,
// so a value the server holds outside the fields' range does not count.
func (e *channelEditor) unsaved() bool {
	if e.name.Text() != e.info.Name || int32(e.position.Value()) != e.loadedPosition ||
		uint32(e.maxUsers.Value()) != e.loadedMaxUsers {
		return true
	}
	if e.desc != nil && e.desc.Changed() {
		return true
	}
	if e.work != nil {
		_, _, rewrite := e.rulesToSave()
		return e.work.dirty || rewrite
	}
	return false
}

// askDiscard closes the dialog, after asking whether to save, discard or
// keep the changes when there are some. done (may be nil) learns whether
// the dialog closed; asking again while the question is open only takes
// the new done.
func (e *channelEditor) askDiscard(done func(closed bool)) {
	if !e.unsaved() {
		e.dialog.Do(func(d *adw.Dialog) { d.ForceClose() })
		if done != nil {
			done(true)
		}
		return
	}
	if done != nil {
		e.settled = done
	}
	if e.discard != nil {
		return
	}
	q := adw.NewAlertDialog(i18n.Tr("Save Changes?"),
		i18n.Tr("Changes to this channel that are not saved will be lost."))
	// TRANSLATORS: Button of the question before closing the channel dialog with unsaved changes: back to the dialog, nothing lost. The underscore marks the access key; the three buttons need different keys.
	q.AddResponse("cancel", i18n.Tr("_Continue Editing"))
	// TRANSLATORS: Button of the question before closing the channel dialog with unsaved changes: close without saving. The underscore marks the access key; the three buttons need different keys.
	q.AddResponse("discard", i18n.Tr("_Discard"))
	// TRANSLATORS: Button of the question before closing the channel dialog with unsaved changes: save and close. The underscore marks the access key; the three buttons need different keys.
	q.AddResponse("save", i18n.Tr("_Save"))
	q.SetResponseAppearance("discard", adw.ResponseDestructive)
	q.SetResponseAppearance("save", adw.ResponseSuggested)
	q.SetResponseEnabled("save", e.tie.here())
	q.SetDefaultResponse("cancel")
	q.SetCloseResponse("cancel")
	q.ConnectResponse(e.onResponse(func(e *channelEditor, response string) {
		e.discard = nil
		switch response {
		case "discard":
			e.dialog.Do(func(d *adw.Dialog) { d.ForceClose() })
			e.settle(true)
		case "save":
			e.save()
		default:
			e.settle(false)
		}
	}))
	e.discard = q
	e.dialog.Do(func(d *adw.Dialog) { q.Present(d) })
}

// settle tells whoever waits for the question before closing (see
// askDiscard) whether the dialog closed.
func (e *channelEditor) settle(closed bool) {
	if done := e.settled; done != nil {
		e.settled = nil
		done(closed)
	}
}

// rulesToSave returns the channel's own rules as saving writes them, the
// place of each of the editor's rules among them (-1: not there), and
// whether the password rewrites them: only a password set, changed,
// removed or protected does; other changes leave them as they are.
func (e *channelEditor) rulesToSave() (rules []bus.ACLRuleInfo, at []int, rewrite bool) {
	pw := e.password.Text()
	if pw != e.origPW || e.protectPW {
		rules, at = withPassword(e.work.ownRules, pw, e.protectPW)
		return rules, at, true
	}
	return slices.Clone(e.work.ownRules), nil, false
}

// ownGroups are the groups an ACL write must repeat: the server replaces
// all of a channel's group definitions with the ones sent. Those are the
// channel's own groups and inherited groups it modifies locally.
func ownGroups(groups []bus.ACLGroupInfo) []bus.ACLGroupInfo {
	var out []bus.ACLGroupInfo
	for _, g := range groups {
		if !g.Inherited || len(g.UsersAdd) > 0 || len(g.UsersRemove) > 0 || !g.InheritUsers || !g.Inheritable {
			out = append(out, g)
		}
	}
	return out
}

func loadingLabel() *adw.Spinner {
	s := adw.NewSpinner()
	s.SetSizeRequest(32, 32)
	s.SetHAlign(gtk.AlignCenter)
	s.SetMarginTop(48)
	return s
}
