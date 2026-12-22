package channeltree

import (
	"slices"

	"fmt"
	"strconv"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/rowmenu"
	"github.com/one337/murmel/internal/ui/weakref"
)

const (
	iconExpanderCollapsed = "pan-end-symbolic"
	iconExpanderExpanded  = "pan-down-symbolic"
	iconMuted             = "microphone-disabled-symbolic"
	iconDeafened          = "audio-volume-muted-symbolic"
	iconSpeaking          = "audio-input-microphone-symbolic"
	iconPrioritySpeaker   = "starred-symbolic"
	iconRecording         = "media-record-symbolic"
	iconCurrentChannel    = "mark-location-symbolic"
	iconDragHandle        = "list-drag-handle-symbolic"
	// While a user is being moved with the keyboard: the mark on the
	// user and on the channels they cannot be moved to.
	iconMoving      = "mail-forward-symbolic"
	iconMoveBlocked = "action-unavailable-symbolic"
	// The emblem on a mute or deafen icon when the server keeps the user
	// from speaking or hearing.
	emblemServer = "changes-prevent-symbolic"
	// The server does not let the user into the channel. It says nothing
	// about a password.
	iconNoEntry = "changes-prevent-symbolic"
	// A state icon is a 20 px square: the 16 px icon in its upper left
	// corner, the 9 px emblem in its lower right one, so the emblem covers
	// only the icon's outermost corner.
	stateUnitPx     = 20
	emblemSizePx    = 9
	emblemOutlinePx = 1
	// What one set for oneself: the person a volume or mute applies to,
	// with a wrench for a changed volume and a cross for being muted (all
	// three are shipped in the GResource, see data/icons/symbolic).
	iconPerson       = "murmel-person-symbolic"
	emblemAdjusted   = "murmel-wrench-symbolic"
	emblemLocalMuted = "murmel-cross-symbolic"

	avatarSizePx     = 32
	indentPerDepthPx = 16
)

type channelRowWidgets struct {
	root    *gtk.ListBoxRow
	chevron *gtk.Button
	here    *gtk.Image
	lock    *gtk.Image // shown where one may not enter
	name    *gtk.Label
	count   *gtk.Label
	badge   *unreadBadge
	// tip is the content's tooltip (see hoverTip).
	tip *hoverTip
	// stack shows who is in the channel as small avatars (the count and
	// here show it instead in overviewCount); mode and ov are what it
	// shows.
	stack *userStack
	mode  overviewMode
	ov    channelOverview

	users   int  // users in the channel
	current bool // one is in this channel oneself
	noEntry bool // see treeModel.noEntry
	// selfBelow: one's own channel is hidden in this closed channel (see
	// treeModel.selfBelow).
	selfBelow bool
	text      rowText

	// box holds the row's content and its indent; content wraps it (see
	// rowContent) and carries the tooltip.
	box     *gtk.Box
	content *gtk.Box
	depth   int
	// lines are the row's tree lines.
	lines rowLines
	// kids and expanded are the channel's; focused whether the row has
	// the keyboard focus (see publishExpanded).
	kids, expanded, focused bool
	// shown is what update last showed, so that an unchanged channel is
	// left alone.
	shown    channelShown
	hasShown bool
	// move is what the channel is while a user is being moved (see
	// move.go); blocked shows that the user cannot be moved here.
	move    moveMark
	blocked *gtk.Image
}

// channelShown is what a channel row shows of its channel.
type channelShown struct {
	name           string
	users          int
	kids, expanded bool
}

type userRowWidgets struct {
	root   *gtk.ListBoxRow
	handle *gtk.Image // drag handle, shown on hover when the user can be moved
	avatar *adw.Avatar
	name   *gtk.Label
	badge  *unreadBadge
	icons  map[string]*gtk.Image
	// mic and speaker show being muted and deafened, with a lock when
	// the server is (one of) the reason(s).
	mic, speaker *stateIcon
	// localAudio shows a volume changed or muted for oneself.
	localAudio *emblemUnit

	user  bus.UserInfo
	local localAudio
	text  rowText

	box   *gtk.Box // the row's content, with its indent
	depth int
	// lines are the row's tree lines.
	lines rowLines
	// movable is whether the handle offers dragging (see
	// refreshDragHandles); movableSet once it was set.
	movable, movableSet bool
	// moveBadge shows that the user is being moved (see move.go).
	moveBadge *gtk.Image
}

// rowText is what a row tells assistive technologies: its name and, as
// description, its state (see announce.go).
type rowText struct {
	name, desc string
	set        bool
	// unread is the current number of unread messages, shownUnread the
	// one in the description.
	unread, shownUnread int
	// told is the state last told, in the description or announced.
	told []part
}

// apply gives row its name and description where they changed. The
// description of the focused row stays as it is until the focus leaves:
// screen readers read a changed description out whole, as if every state
// in it were new, and nothing when it becomes empty. A changed state is
// announced instead, all changes at once in one line; new unread messages
// are not (they would be on every message).
func (a *rowText) apply(row *gtk.ListBoxRow, name string, parts []part) {
	d := a.desc
	if !a.set || !row.HasFocus() {
		a.shownUnread = a.unread
		d = describe(parts, a.shownUnread)
	} else if msg := changeText(a.told, parts); msg != "" {
		announce(row, msg)
	}
	a.told = parts
	var props []gtk.AccessibleProperty
	var vals []coreglib.Value
	if !a.set || name != a.name {
		props = append(props, gtk.AccessiblePropertyLabel)
		vals = append(vals, *coreglib.NewValue(name))
	}
	if !a.set || d != a.desc {
		props = append(props, gtk.AccessiblePropertyDescription)
		vals = append(vals, *coreglib.NewValue(d))
	}
	a.name, a.desc, a.set = name, d, true
	if len(props) > 0 {
		row.UpdateProperty(props, vals)
	}
}

// announce asks screen readers to say msg. Without an accessibility bus
// GTK falls back to a context that cannot announce and crashes when asked
// to (GTK 4.24), so it is only asked where a screen reader can listen.
func announce(row *gtk.ListBoxRow, msg string) {
	ctx := row.AtContext()
	if ctx == nil || coreglib.BaseObject(ctx).Type().Name() == "GtkTestATContext" {
		return
	}
	row.Announce(msg, gtk.AccessibleAnnouncementPriorityMedium)
}

// rowContent wraps a row's content. The wrapper's role keeps it and
// everything in it from assistive technologies, as the row itself names
// what they show; the role can only be given when the wrapper is created
// (GTK sets the "hidden" state of each widget itself whenever it is
// shown). A row's tooltip belongs on the wrapper, as a hoverTip. The
// content lies in an overlay that carries the row's tree lines when they
// are shown (see rowLines), which is returned as well.
func rowContent(content *gtk.Box) (*gtk.Box, *gtk.Overlay) {
	b := gtk.NewBuilderFromString(`<interface><object class="GtkBox" id="box">
<property name="accessible-role">none</property></object></interface>`)
	wrap := b.GetObject("box").Cast().(*gtk.Box)
	content.SetHExpand(true)
	host := newLinesHost(content)
	host.SetHExpand(true)
	wrap.Append(host)
	return wrap, host
}

// newTreeRow builds a row that assistive technologies know as an item of
// a tree, so that they read its level (see setLevel). The role can only
// be given when the row is created.
func newTreeRow() *gtk.ListBoxRow {
	b := gtk.NewBuilderFromString(`<interface><object class="GtkListBoxRow" id="row">
<property name="accessible-role">tree-item</property></object></interface>`)
	row := b.GetObject("row").Cast().(*gtk.ListBoxRow)
	redrawWhenLit(row)
	return row
}

// setLevel tells assistive technologies how deep row lies in the tree,
// counted from 1 for the root channel.
func setLevel(row *gtk.ListBoxRow, level int) {
	// GTK reads the level as an int; a 64-bit GValue would not arrive.
	l := int32(level) //nolint:gosec // one level per channel above the row
	row.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLevel},
		[]coreglib.Value{*coreglib.NewValue(l)})
}

// hoverTip is a tooltip that assistive technologies do not read: GTK
// reads the tooltip text of a row's content where the row's description
// is empty, which would read out hints for the mouse or say more than
// the description does (see rowText.apply).
type hoverTip struct {
	w    *gtk.Widget
	text string
}

func newHoverTip(w gtk.Widgetter) *hoverTip {
	h := &hoverTip{w: gtk.BaseWidget(w)}
	h.w.SetHasTooltip(true)
	h.w.ConnectQueryTooltip(func(_, _ int, _ bool, tip *gtk.Tooltip) bool {
		if h.text == "" {
			return false
		}
		tip.SetText(h.text)
		return true
	})
	return h
}

func (h *hoverTip) set(text string) {
	if h.text != text {
		h.text = text
		h.w.TriggerTooltipQuery()
	}
}

// unreadBadge is the unread-messages pill shown next to a name.
type unreadBadge struct {
	*gtk.Label
	tip *hoverTip
}

func newBadge() *unreadBadge {
	b := gtk.NewLabel("")
	b.AddCSSClass("unread-badge")
	b.AddCSSClass("numeric")
	b.SetVAlign(gtk.AlignCenter)
	b.SetVisible(false)
	return &unreadBadge{Label: b, tip: newHoverTip(b)}
}

// showUnread shows n unread messages on the badge (hidden at 0).
func showUnread(b *unreadBadge, n int) {
	b.SetVisible(n > 0)
	switch {
	case n > 99:
		b.SetText("99+")
	case n > 0:
		b.SetText(strconv.Itoa(n))
	}
	if n > 0 {
		b.tip.set(fmt.Sprintf(i18n.Tr("Unread messages: %d"), n))
	}
}

// newChevron is the button that opens and closes a channel with the
// mouse; the keyboard uses Left and Right on the row instead.
func newChevron() *gtk.Button {
	b := gtk.NewButtonFromIconName(iconExpanderExpanded)
	b.AddCSSClass("flat")
	b.SetHasFrame(false)
	b.SetCanFocus(false)
	return b
}

// chevronSpacer takes exactly a chevron's room without showing or reacting.
func chevronSpacer() *gtk.Button {
	b := newChevron()
	b.SetOpacity(0)
	b.SetCanTarget(false)
	return b
}

func newChannelRow(m *treeModel, id uint32, toggle func(), menu func(x, y float64), pick func()) *channelRowWidgets {
	n := m.channels[id]
	r := &channelRowWidgets{}

	r.chevron = newChevron()
	r.chevron.SetTooltipText(i18n.Tr("Expand or collapse"))
	r.chevron.ConnectClicked(toggle)

	r.name = gtk.NewLabel(n.info.Name)
	r.name.AddCSSClass("channel-name")
	r.name.SetXAlign(0.0)
	r.name.SetEllipsize(pango.EllipsizeEnd)

	r.count = gtk.NewLabel("")
	r.count.AddCSSClass("dimmed")
	r.badge = newBadge()

	// "You are here" marker for the channel the local user is in.
	r.blocked = gtk.NewImageFromIconName(iconMoveBlocked)
	r.blocked.SetVisible(false)

	r.here = gtk.NewImageFromIconName(iconCurrentChannel)
	r.here.AddCSSClass("here-icon")
	r.here.SetTooltipText(i18n.Tr("You are in this channel"))

	r.lock = gtk.NewImageFromIconName(iconNoEntry)
	r.lock.AddCSSClass("dimmed")
	r.lock.SetVisible(false)
	newHoverTip(r.lock).set(upperFirst(noEntryPart().text))

	box := gtk.NewBox(gtk.OrientationHorizontal, 6)
	box.Append(r.chevron)
	box.Append(r.name)
	box.Append(r.badge.Label)
	box.Append(expander())
	box.Append(r.blocked)
	box.Append(r.lock)
	box.Append(r.here)
	box.Append(r.count)
	r.stack = newUserStack()
	r.stack.box.SetVisible(false)
	box.Append(r.stack.box)
	r.box = box
	r.content, r.lines.host = rowContent(box)
	r.tip = newHoverTip(r.content)
	r.root = newTreeRow()
	r.depth = -1
	r.setDepth(depthOf(m, id))
	r.root.SetChild(r.content)
	r.root.SetActivatable(true)
	r.root.SetSelectable(true)
	r.showCurrent(id == m.selfChannel() && m.hasSelf())
	if menu != nil {
		rowmenu.Attach(r.root, menu)
	}
	if pick != nil {
		onClick(r.root, pick)
	}
	r.update(n)
	return r
}

func newUserRow(m *treeModel, session uint32, menu func(x, y float64), open func()) *userRowWidgets {
	u := m.users[session]
	r := &userRowWidgets{icons: map[string]*gtk.Image{}}

	r.avatar = adw.NewAvatar(avatarSizePx, u.Name, true)
	r.name = gtk.NewLabel(u.Name)
	r.name.AddCSSClass("user-name")
	r.name.SetXAlign(0.0)
	r.name.SetHExpand(false)
	r.name.SetEllipsize(pango.EllipsizeEnd)

	r.mic, r.speaker = newStateIcon(iconMuted), newStateIcon(iconDeafened)
	for _, ic := range []struct {
		name string
		on   func(bus.UserInfo) bool
	}{
		{iconPrioritySpeaker, func(u bus.UserInfo) bool { return u.PrioritySpeaker }},
		{iconRecording, func(u bus.UserInfo) bool { return u.Recording }},
	} {
		img := gtk.NewImageFromIconName(ic.name)
		img.SetVisible(ic.on(u))
		r.icons[ic.name] = img
	}
	speak := gtk.NewImageFromIconName(iconSpeaking)
	speak.SetVisible(false)
	r.icons[iconSpeaking] = speak

	r.badge = newBadge()
	r.localAudio = newEmblemUnit(gtk.NewImageFromIconName(iconPerson), "")
	box := gtk.NewBox(gtk.OrientationHorizontal, 6)
	// An invisible twin of the channel chevron: the avatar starts where
	// the channel's name does. The drag handle lies on top of it.
	slot := gtk.NewOverlay()
	slot.SetChild(chevronSpacer())
	r.handle = gtk.NewImageFromIconName(iconDragHandle)
	r.handle.AddCSSClass("user-drag-handle")
	r.handle.SetTooltipText(i18n.Tr("Drag into another channel"))
	slot.AddOverlay(r.handle)
	box.Append(slot)
	box.Append(r.avatar)
	box.Append(r.name)
	box.Append(r.badge.Label)
	box.Append(expander())
	box.Append(r.localAudio.root)
	for _, k := range []string{iconSpeaking, iconPrioritySpeaker, iconRecording} {
		box.Append(r.icons[k])
	}
	box.Append(r.mic.root)
	box.Append(r.speaker.root)
	r.moveBadge = gtk.NewImageFromIconName(iconMoving)
	r.moveBadge.AddCSSClass("move-badge")
	r.moveBadge.SetVisible(false)
	box.Append(r.moveBadge)
	r.box = box
	r.root = newTreeRow()
	r.depth = -1
	r.setDepth(depthOf(m, u.Channel))
	content, host := rowContent(box)
	r.lines.host = host
	r.root.SetChild(content)
	r.root.SetActivatable(true)
	r.root.SetSelectable(true)
	r.root.AddCSSClass("user-row")
	if u.Session == m.self {
		r.root.AddCSSClass("self-user")
	}
	if menu != nil {
		rowmenu.Attach(r.root, menu)
	}
	// A click opens the conversation with the user, also when the row is
	// the chat target already.
	if open != nil {
		onClick(r.root, open)
	}
	r.update(u, m.speaking[session])
	return r
}

// onClick calls f on a single click on row with the primary button.
func onClick(row *gtk.ListBoxRow, f func()) {
	click := gtk.NewGestureClick()
	click.SetButton(gdk.BUTTON_PRIMARY)
	click.ConnectReleased(func(n int, _, _ float64) {
		if n == 1 {
			f()
		}
	})
	row.AddController(click)
}

// onFocusEnter calls f when the keyboard focus enters row.
func onFocusEnter(row *gtk.ListBoxRow, f func()) {
	c := gtk.NewEventControllerFocus()
	c.ConnectEnter(f)
	row.AddController(c)
}

// onFocusLeave calls f when the keyboard focus leaves row.
func onFocusLeave(row *gtk.ListBoxRow, f func()) {
	c := gtk.NewEventControllerFocus()
	c.ConnectLeave(f)
	row.AddController(c)
}

// setDepth indents the row for its depth in the tree.
func (r *channelRowWidgets) setDepth(depth int) {
	if r.depth != depth {
		r.depth = depth
		r.box.SetMarginStart(indentPerDepthPx * depth)
		setLevel(r.root, depth+1)
	}
}

// setDepth indents the row like its channel's row (depth is the
// channel's); the user lies one level below the channel.
func (r *userRowWidgets) setDepth(depth int) {
	if r.depth != depth {
		r.depth = depth
		r.box.SetMarginStart(indentPerDepthPx * depth)
		setLevel(r.root, depth+2)
	}
}

// setCurrent marks the channel one is in oneself.
func (r *channelRowWidgets) setCurrent(current bool) {
	if r.current != current {
		r.showCurrent(current)
		r.announce()
	}
}

func (r *channelRowWidgets) showCurrent(current bool) {
	r.current = current
	r.here.SetVisible(current && r.mode == overviewCount)
	if current {
		r.root.AddCSSClass("current-channel")
		r.tip.set(i18n.Tr("You are in this channel"))
	} else {
		r.root.RemoveCSSClass("current-channel")
		r.tip.set(i18n.Tr("Double-click to join"))
	}
}

func depthOf(m *treeModel, channelID uint32) int {
	d := 0
	// The bound guards against a (server-side) parent cycle.
	for !isRoot(channelID) && d < 64 {
		if _, ok := m.channels[channelID]; !ok {
			break
		}
		d++
		channelID = m.parentOf(channelID)
	}
	return d
}

func (r *channelRowWidgets) update(n *channelNode) {
	hasKids := len(n.children) > 0 || len(n.users) > 0 || len(n.listeners) > 0
	shown := channelShown{name: n.info.Name, users: len(n.users), kids: hasKids, expanded: n.expanded}
	if r.hasShown && shown == r.shown {
		return
	}
	r.shown, r.hasShown = shown, true
	r.name.SetText(n.info.Name)
	// Without children the chevron keeps its place (invisible, not
	// clickable), so sibling channel names line up.
	r.chevron.SetOpacity(boolOpacity(hasKids))
	r.chevron.SetCanTarget(hasKids)
	if n.expanded {
		r.chevron.SetIconName(iconExpanderExpanded)
	} else {
		r.chevron.SetIconName(iconExpanderCollapsed)
	}
	// Every channel tells assistive technologies whether it is open, an
	// empty one too: a state that appeared when a user enters would be
	// announced like a change.
	r.kids, r.expanded = hasKids, n.expanded
	r.publishExpanded()
	if len(n.users) > 0 {
		r.count.SetText(fmt.Sprintf("%d", len(n.users)))
	}
	r.count.SetVisible(len(n.users) > 0 && r.mode == overviewCount)
	r.users = len(n.users)
	r.announce()
}

// publishExpanded tells assistive technologies whether the channel is open,
// only while its row has the focus and only for a channel with content:
// screen readers announce such a state appearing on any row (a row added
// when a channel opens, an empty channel a user enters elsewhere) as if
// the focused row had changed.
func (r *channelRowWidgets) publishExpanded() {
	if r.focused && r.kids {
		r.setExpandedState(r.expanded)
	} else {
		r.root.ResetState(gtk.AccessibleStateExpanded)
	}
}

func (r *channelRowWidgets) setExpandedState(expanded bool) {
	// GTK reads "boolean or undefined" states as an int (-1 is
	// undefined); a boolean GValue would read as false.
	open := int32(0)
	if expanded {
		open = 1
	}
	r.root.UpdateState([]gtk.AccessibleState{gtk.AccessibleStateExpanded},
		[]coreglib.Value{*coreglib.NewValue(open)})
}

func (r *channelRowWidgets) announce() {
	r.text.apply(r.root, r.name.Text(), r.parts())
}

// parts is the row's state for assistive technologies.
func (r *channelRowWidgets) parts() []part {
	var parts []part
	if r.mode == overviewCount {
		parts = channelParts(r.users, r.kids, r.current)
	} else {
		parts = overviewParts(r.ov, r.kids)
	}
	if r.selfBelow && !slices.ContainsFunc(parts, func(p part) bool { return p.key == keyBelowHere }) {
		parts = append(parts, belowHerePart())
	}
	if r.noEntry {
		parts = append([]part{noEntryPart()}, parts...)
	}
	if p, ok := r.move.part(); ok {
		parts = append([]part{p}, parts...)
	}
	return parts
}

// setSelfBelow marks the closed channel one's own channel is hidden in.
func (r *channelRowWidgets) setSelfBelow(on bool) {
	if r.selfBelow == on {
		return
	}
	r.selfBelow = on
	setClass(r.root, "self-below", on)
	r.announce()
}

// setNoEntry shows whether one may not enter the channel.
func (r *channelRowWidgets) setNoEntry(on bool) {
	if r.noEntry == on {
		return
	}
	r.noEntry = on
	r.lock.SetVisible(on)
	r.announce()
}

// showOverview shows o in the way mode asks for: as avatars, at most
// direct and sub of them in the two groups, or as the count of users and
// the marker of one's own channel. user and apply look up a user and give
// an avatar its picture.
func (r *channelRowWidgets) showOverview(mode overviewMode, o channelOverview, direct, sub int, self uint32,
	user func(uint32) (bus.UserInfo, bool), apply func(*adw.Avatar, bus.UserInfo)) {
	r.mode, r.ov = mode, o
	avatars := mode != overviewCount
	r.here.SetVisible(r.current && !avatars)
	r.count.SetVisible(r.users > 0 && !avatars)
	r.stack.box.SetVisible(avatars)
	if avatars {
		r.stack.show(o, direct, sub, self, user, apply)
		r.stack.tip.set(overviewTip(r.name.Text(), overviewParts(o, r.kids)))
	}
	r.announce()
}

func (r *channelRowWidgets) setUnread(n int) {
	if n == r.text.unread {
		return
	}
	showUnread(r.badge, n)
	r.text.unread = n
	r.announce()
}

func (r *userRowWidgets) update(u bus.UserInfo, speaking bool) {
	r.name.SetText(u.Name)
	r.avatar.SetText(u.Name)
	mic := micState(u)
	muted := mic.on
	r.mic.show(mic, speaking)
	r.speaker.show(speakerState(u), false)
	r.icons[iconPrioritySpeaker].SetVisible(u.PrioritySpeaker)
	r.icons[iconRecording].SetVisible(u.Recording)
	setTooltip(r.icons[iconPrioritySpeaker], iconTooltip(stateIf{u.PrioritySpeaker, statePrioritySpeaker}))
	setTooltip(r.icons[iconRecording], iconTooltip(stateIf{u.Recording, stateRecording}))
	// Speech while muted (the own microphone's voice detection) is not
	// transmitted: the crossed-out microphone lights up yellow instead of a
	// second, misleading microphone icon, and the name stays regular.
	r.icons[iconSpeaking].SetVisible(speaking && !muted)
	setBold(r.name, speaking && !muted)
	r.user = u
	r.announce()
}

// iconState is what a mute or deafen icon shows: whether it is shown,
// whether it carries the lock, and its tooltip naming every reason.
type iconState struct {
	on, locked bool
	tip        string
}

// micState is the crossed-out microphone: shown when the user is muted
// for any reason, locked when the server is among them. Being deafened
// comes with being muted the same way.
func micState(u bus.UserInfo) iconState {
	self, server := u.SelfMuted || u.SelfDeafened, u.Muted || u.Deafened
	return iconState{
		on:     self || server || u.Suppressed,
		locked: server || u.Suppressed,
		tip: iconTooltip(stateIf{self, stateSelfMuted}, stateIf{server, stateServerMuted},
			stateIf{u.Suppressed, stateSuppressed}),
	}
}

// speakerState is the muted speaker: shown when the user is deafened,
// locked when the server deafened them.
func speakerState(u bus.UserInfo) iconState {
	return iconState{
		on:     u.SelfDeafened || u.Deafened,
		locked: u.Deafened,
		tip:    iconTooltip(stateIf{u.SelfDeafened, stateSelfDeafened}, stateIf{u.Deafened, stateServerDeafened}),
	}
}

// emblemUnit is a state icon in its 20 px square with an emblem at its
// lower right corner; the emblem has no name of its own. Both start
// hidden.
type emblemUnit struct {
	root   *gtk.Overlay
	image  *gtk.Image
	emblem *gtk.Image
}

func newEmblemUnit(image *gtk.Image, emblem string) *emblemUnit {
	u := &emblemUnit{image: image, emblem: presentationImage(emblem)}
	u.root = gtk.NewOverlay()
	u.root.SetChild(u.image)
	u.root.SetSizeRequest(stateUnitPx, stateUnitPx)
	u.root.SetVAlign(gtk.AlignCenter)
	u.image.SetHAlign(gtk.AlignStart)
	u.image.SetVAlign(gtk.AlignStart)
	u.emblem.SetPixelSize(emblemSizePx)
	u.emblem.SetHAlign(gtk.AlignEnd)
	u.emblem.SetVAlign(gtk.AlignEnd)
	// Room for the emblem's 1 px outline (style.css) inside the unit.
	u.emblem.SetMarginEnd(emblemOutlinePx)
	u.emblem.SetMarginBottom(emblemOutlinePx)
	// Hovering the emblem shows the icon's tooltip.
	u.emblem.SetCanTarget(false)
	u.emblem.AddCSSClass("state-emblem")
	u.emblem.SetVisible(false)
	u.root.AddOverlay(u.emblem)
	u.root.SetVisible(false)
	return u
}

// stateIcon is a user row's mute or deafen icon, named for assistive
// technologies like its tooltip, with the lock at its lower right corner.
type stateIcon struct {
	*emblemUnit
	state iconState
}

func newStateIcon(icon string) *stateIcon {
	return &stateIcon{emblemUnit: newEmblemUnit(gtk.NewImageFromIconName(icon), emblemServer)}
}

// presentationImage is an icon that assistive technologies skip; the role
// can only be given when the image is created.
func presentationImage(icon string) *gtk.Image {
	b := gtk.NewBuilderFromString(`<interface><object class="GtkImage" id="img">
<property name="accessible-role">presentation</property></object></interface>`)
	img := b.GetObject("img").Cast().(*gtk.Image)
	img.SetFromIconName(icon)
	return img
}

// show applies the state; a shown microphone lights up while the user's
// voice is detected (see update).
func (s *stateIcon) show(st iconState, speaking bool) {
	if st == s.state {
		s.light(st.on && speaking)
		return
	}
	s.state = st
	s.root.SetVisible(st.on)
	s.emblem.SetVisible(st.on && st.locked)
	setTooltip(s.image, st.tip)
	if st.tip == "" {
		s.image.ResetProperty(gtk.AccessiblePropertyLabel)
	} else {
		s.image.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
			[]coreglib.Value{*coreglib.NewValue(st.tip)})
	}
	s.light(st.on && speaking)
}

func (s *stateIcon) light(on bool) {
	if on {
		s.image.AddCSSClass("muted-speaking")
	} else {
		s.image.RemoveCSSClass("muted-speaking")
	}
}

// setTooltip leaves an unchanged tooltip alone: rows update on every word
// spoken.
func setTooltip(img *gtk.Image, text string) {
	if img.TooltipText() != text {
		img.SetTooltipText(text)
	}
}

func (r *userRowWidgets) announce() {
	r.text.apply(r.root, r.user.Name, userParts(r.user, r.local))
}

func (r *userRowWidgets) setUnread(n int) {
	if n == r.text.unread {
		return
	}
	showUnread(r.badge, n)
	r.text.unread = n
	r.announce()
}

// setLocalAudio shows what one set for oneself: nothing at 100 %, the
// person with a wrench for another volume (the level in the tooltip), the
// person with a cross in the error colour when muted for oneself, also
// when a volume is set (the tooltip then tells both).
func (r *userRowWidgets) setLocalAudio(a localAudio) {
	u := r.localAudio
	volume, adjusted := percent(a.volume), !isDefaultVolume(a.volume)
	u.image.RemoveCSSClass("local-muted")
	u.emblem.RemoveCSSClass("local-muted")
	switch {
	case a.muted && adjusted:
		// TRANSLATORS: Tooltip of the icon on a user's row when one muted
		// them for oneself and also set their volume; %d is the volume in
		// percent.
		u.image.SetTooltipText(fmt.Sprintf(i18n.Tr("Muted for you, volume %d%%"), volume))
	case a.muted:
		u.image.SetTooltipText(i18n.Tr("Muted for you"))
	case adjusted:
		u.image.SetTooltipText(fmt.Sprintf(i18n.Tr("Volume for you: %d%%"), volume))
	}
	if a.muted {
		u.emblem.SetFromIconName(emblemLocalMuted)
		u.image.AddCSSClass("local-muted")
		u.emblem.AddCSSClass("local-muted")
	} else {
		u.emblem.SetFromIconName(emblemAdjusted)
	}
	shown := a.muted || adjusted
	u.root.SetVisible(shown)
	u.emblem.SetVisible(shown)
	r.local = a
	r.announce()
}

func percent(v float64) int { return int(v*100 + 0.5) }

func boolOpacity(on bool) float64 {
	if on {
		return 1
	}
	return 0
}

func setBold(lbl *gtk.Label, bold bool) {
	attr := pango.NewAttrList()
	if bold {
		attr.Insert(pango.NewAttrWeight(pango.WeightBold))
	}
	lbl.SetAttributes(attr)
}

// ChannelMenuActions bundles the action callbacks used by buildChannelMenu.
type ChannelMenuActions struct {
	Join          func(uint32)
	Listen        func(uint32)
	StopListening func(uint32)
	CreateSub     func(uint32)
	Edit          func(uint32)
	Delete        func(uint32)
}

// buildChannelMenu assembles the channel context menu. Entries are enabled
// by the local user's permissions (channelMenuPerms); the returned refresh
// re-evaluates them, e.g. when the server answers a permission query while
// the menu is open.
func buildChannelMenu(m *treeModel, id uint32, a ChannelMenuActions) (*gtk.PopoverMenu, func()) {
	group := gio.NewSimpleActionGroup()
	acts := map[string]*gio.SimpleAction{}
	add := func(name string, cb func(uint32)) {
		act := gio.NewSimpleAction(name, nil)
		if cb != nil {
			act.ConnectActivate(func(*glib.Variant) { cb(id) })
		}
		act.SetEnabled(false)
		group.AddAction(act)
		acts[name] = act
	}
	add("join", a.Join)
	add("listen", a.Listen)
	add("stop-listening", a.StopListening)
	add("create-sub", a.CreateSub)
	add("edit", a.Edit)
	add("remove", a.Delete)

	refresh := func() {
		st := channelMenuPerms(m, id)
		acts["join"].SetEnabled(a.Join != nil && st.join)
		acts["listen"].SetEnabled(a.Listen != nil && st.listenEntry == listenStart && st.listen)
		acts["stop-listening"].SetEnabled(a.StopListening != nil && st.listenEntry == listenStop)
		acts["create-sub"].SetEnabled(a.CreateSub != nil && st.createSub)
		acts["edit"].SetEnabled(a.Edit != nil && st.edit)
		acts["remove"].SetEnabled(a.Delete != nil && st.remove)
	}
	refresh()

	menu := gio.NewMenu()
	// TRANSLATORS: Context menu entry: move yourself into this channel.
	menu.Append(i18n.Tr("Join"), "ctx.join")
	// The entry is chosen when the menu opens; a refresh only greys it.
	switch channelMenuPerms(m, id).listenEntry {
	case listenStart:
		// TRANSLATORS: Context menu entry: listen in on this channel
		// without joining it.
		menu.Append(i18n.Tr("Listen"), "ctx.listen")
	case listenStop:
		// TRANSLATORS: Context menu entry on a channel one listens to
		// without being in it.
		menu.Append(i18n.Tr("Stop Listening"), "ctx.stop-listening")
	}
	menu.Append(i18n.Tr("Create sub-channel…"), "ctx.create-sub")
	menu.Append(i18n.Tr("Edit…"), "ctx.edit")
	menu.Append(i18n.Tr("Remove…"), "ctx.remove")

	pm := gtk.NewPopoverMenuFromModel(menu)
	pm.InsertActionGroup("ctx", group)
	return pm, refresh
}

// UserMenuActions bundles the action callbacks used by buildUserMenu.
type UserMenuActions struct {
	IsMuted    bool // current server-mute state for the toggle label
	IsDeafened bool // current server-deafen state

	// Local audio (for oneself only; nil SetLocalAudio hides the section,
	// e.g. on one's own row).
	LocalAudio    localAudio
	SetLocalAudio func(localAudio)

	Message func()
	Move    func()
	// MoveTo starts choosing the channel to move the user to with the
	// keyboard (see move.go).
	MoveTo     func()
	Mute       func()
	Unsuppress func()
	Deafen     func()
	Priority   func()
	Kick       func()
	Ban        func()
	Register   func()
	Stats      func()
}

// buildUserMenu assembles the user context menu. Entries are enabled by
// the local user's permissions (userMenuPerms); the returned refresh
// re-evaluates them.
func buildUserMenu(m *treeModel, session uint32, a UserMenuActions) (*gtk.PopoverMenu, func()) {
	group := gio.NewSimpleActionGroup()
	acts := map[string]*gio.SimpleAction{}
	cbs := map[string]func(){}
	add := func(name string, cb func()) {
		act := gio.NewSimpleAction(name, nil)
		if cb != nil {
			act.ConnectActivate(func(*glib.Variant) { cb() })
		}
		act.SetEnabled(false)
		group.AddAction(act)
		acts[name] = act
		cbs[name] = cb
	}
	add("message", a.Message)
	add("move", a.Move)
	add("move-to", a.MoveTo)
	add("mute", a.Mute)
	add("unsuppress", a.Unsuppress)
	add("deafen", a.Deafen)
	add("priority", a.Priority)
	add("kick", a.Kick)
	add("ban", a.Ban)
	add("register", a.Register)
	add("stats", a.Stats)

	refresh := func() {
		st := userMenuPerms(m, session)
		for name, ok := range map[string]bool{
			"message": st.message, "move": st.move, "move-to": st.moveTo, "mute": st.mute,
			"unsuppress": st.unsuppress, "deafen": st.deafen,
			"priority": st.priority, "kick": st.kick, "ban": st.ban,
			"register": st.register, "stats": st.stats,
		} {
			acts[name].SetEnabled(ok && cbs[name] != nil)
		}
	}
	refresh()

	muteLabel := i18n.Tr("Mute on server")
	if a.IsMuted {
		muteLabel = i18n.Tr("Unmute on server")
	}
	deafenLabel := i18n.Tr("Deafen on server")
	if a.IsDeafened {
		deafenLabel = i18n.Tr("Undeafen on server")
	}

	menu := gio.NewMenu()
	root := menu
	menu.Append(i18n.Tr("Send message…"), "ctx.message")
	var volume gtk.Widgetter
	if a.SetLocalAudio != nil {
		state := a.LocalAudio
		mute := gio.NewSimpleActionStateful("local-mute", nil, glib.NewVariantBoolean(state.muted))
		muteRef := weakref.New(mute)
		mute.ConnectActivate(func(*glib.Variant) {
			state.muted = !state.muted
			muteRef.Do(func(mute *gio.SimpleAction) { mute.SetState(glib.NewVariantBoolean(state.muted)) })
			a.SetLocalAudio(state)
		})
		group.AddAction(mute)
		local := gio.NewMenu()
		volume = addVolumeControl(local, group, "local-volume", i18n.Tr("Volume for me"), 0, state.volume, func(v float64) {
			state.volume = v
			a.SetLocalAudio(state)
		})
		local.Append(i18n.Tr("Mute for me"), "ctx.local-mute")
		menu.AppendSection("", local)
	}
	admin := gio.NewMenu()
	menu.AppendSection("", admin)
	menu = admin
	// TRANSLATORS: User menu entry: then the arrow keys pick the channel
	// in the channel list, Enter moves the user there.
	menu.Append(i18n.Tr("Move…"), "ctx.move-to")
	menu.Append(i18n.Tr("Move to my channel"), "ctx.move")
	// Shown only while the user is suppressed (and one may lift it).
	// TRANSLATORS: User menu entry: lets a user speak whom the channel's
	// permissions keep silent, until they change channels.
	unsuppress := gio.NewMenuItem(i18n.Tr("Allow speaking"), "ctx.unsuppress")
	unsuppress.SetAttributeValue("hidden-when", glib.NewVariantString("action-disabled"))
	menu.AppendItem(unsuppress)
	menu.Append(muteLabel, "ctx.mute")
	menu.Append(deafenLabel, "ctx.deafen")
	menu.Append(i18n.Tr("Priority speaker"), "ctx.priority")
	menu.Append(i18n.Tr("Kick…"), "ctx.kick")
	menu.Append(i18n.Tr("Ban…"), "ctx.ban")
	menu.Append(i18n.Tr("Register"), "ctx.register")
	menu.Append(i18n.Tr("View stats"), "ctx.stats")
	pm := gtk.NewPopoverMenuFromModel(root)
	pm.InsertActionGroup("ctx", group)
	if volume != nil {
		pm.AddChild(volume, "local-volume")
	}
	return pm, refresh
}

// expander is an empty widget that takes the free space in a row, so
// names and badges stay left and status icons right.
func expander() *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	b.SetHExpand(true)
	return b
}
