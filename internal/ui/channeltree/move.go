package channeltree

import (
	"fmt"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
)

// Users are moved with the keyboard as well: "Move…" in a user's menu
// starts choosing the channel in the list. The arrow keys then step only
// over channels (Right and Left open and close them as usual), Enter moves
// the user into the focused channel, Escape cancels. The bar below the
// list says so. Channels the user cannot be moved to (the same checks as
// for dragging, see dropTarget) stay reachable, to open them and reach
// their sub-channels, but are marked and Enter does nothing there; Enter
// on the user's own channel ends without moving. A click outside the
// tree, the focus going elsewhere, a context menu or a drag cancels.
// After the move the focus goes to the user's row in the new channel,
// once the server reports it, or after moveAnswerWait to the user where
// they are.

// moveAnswerWait is how long the focus waits for the server to report the
// move before it goes back to the user where they are.
const (
	moveAnswerWaitMs = 5000
	moveAnswerWait   = moveAnswerWaitMs * time.Millisecond
)

// moveMark is what a channel is while a user is being moved.
type moveMark uint8

const (
	moveNone    moveMark = iota
	moveCurrent          // the user's channel: Enter ends without moving
	moveYes              // the local permissions allow it
	moveMaybe            // the server decides
	moveBlocked          // the server will refuse
)

const keyMove = "move"

// part is the mark's text for assistive technologies.
func (m moveMark) part() (part, bool) {
	switch m {
	case moveCurrent:
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a channel's name while a user is being moved: the
		// channel the user is in now.
		return part{keyMove, i18n.Tr("current channel")}, true
	case moveYes:
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a channel's name while a user is being moved: Enter
		// moves the user here.
		return part{keyMove, i18n.Tr("target")}, true
	case moveMaybe:
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a channel's name while a user is being moved: Enter
		// asks the server, which may refuse.
		return part{keyMove, i18n.Tr("target, the server decides")}, true
	case moveBlocked:
		// TRANSLATORS: Part of a comma-separated list that screen readers
		// read after a channel's name while a user is being moved: the user
		// cannot be moved here.
		return part{keyMove, i18n.Tr("locked")}, true
	}
	return part{}, false
}

// setMove shows mark on the channel's row.
func (r *channelRowWidgets) setMove(mark moveMark) {
	if r.move == mark {
		return
	}
	r.move = mark
	setClass(r.root, "move-yes", mark == moveYes)
	setClass(r.root, "move-maybe", mark == moveMaybe)
	setClass(r.root, "move-blocked", mark == moveBlocked)
	r.blocked.SetVisible(mark == moveBlocked)
	r.blocked.SetTooltipText(i18n.Tr("Cannot be moved here"))
	r.announce()
}

// setMoving marks the user's row as the user being moved.
func (r *userRowWidgets) setMoving(on bool) {
	setClass(r.root, "moving-user", on)
	r.moveBadge.SetVisible(on)
	r.moveBadge.SetTooltipText(i18n.Tr("Being moved"))
}

// moving is the user being moved with the keyboard.
type moving struct {
	session uint32
	name    string // the user's name, for when they left
	// click watches for clicks outside the tree on root.
	click *gtk.GestureClick
	root  *gtk.Widget
}

// moveWaiting is a move sent to the server whose answer the focus waits
// for.
type moveWaiting struct {
	session, channel uint32
	timer            glib.SourceHandle
}

// moveBar is the bar below the list while a user is being moved.
type moveBar struct {
	root  *gtk.Box
	title *gtk.Label
}

// moveHintParts are the parts of the bar's hint; each stays on one line.
func moveHintParts() []string {
	return []string{
		// TRANSLATORS: Part of the hint shown while moving a user; the
		// parts are joined with " · " and each is kept on one line.
		i18n.Tr("Arrow keys pick the channel"),
		// TRANSLATORS: Part of the hint shown while moving a user.
		i18n.Tr("Enter moves"),
		// TRANSLATORS: Part of the hint shown while moving a user.
		i18n.Tr("Escape cancels"),
	}
}

// moveHint joins the hint's parts; the spaces inside a part do not break,
// so a narrow bar wraps only between the parts.
func moveHint() string {
	parts := moveHintParts()
	for i, p := range parts {
		parts[i] = strings.ReplaceAll(p, " ", " ")
	}
	return strings.Join(parts, " · ")
}

func newMoveBar(cancel func()) *moveBar {
	b := &moveBar{}
	b.title = gtk.NewLabel("")
	b.title.AddCSSClass("heading")
	b.title.SetXAlign(0)
	b.title.SetWrap(true)
	hint := gtk.NewLabel(moveHint())
	hint.AddCSSClass("caption")
	hint.SetXAlign(0)
	hint.SetWrap(true)
	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetHExpand(true)
	text.Append(b.title)
	text.Append(hint)
	btn := gtk.NewButtonWithLabel(i18n.Tr("Cancel"))
	btn.SetVAlign(gtk.AlignCenter)
	btn.ConnectClicked(cancel)
	b.root = gtk.NewBox(gtk.OrientationHorizontal, 8)
	b.root.AddCSSClass("move-bar")
	b.root.Append(text)
	b.root.Append(btn)
	b.root.SetVisible(false)
	return b
}

// startMove starts choosing the channel to move session to: the focus goes
// to the user's channel.
func (t *Tree) startMove(session uint32) {
	if t.moving != nil {
		t.endMove()
	}
	t.stopMoveWait()
	u, ok := t.model.users[session]
	if !ok || t.drag != nil || !canDragUser(t.model, session) {
		return
	}
	if _, shown := t.channelRows[u.Channel]; !shown {
		t.model.openTo(t.model.parentOf(u.Channel))
		t.rebuildPending = true
	}
	t.flushRebuild()
	t.moving = &moving{session: session, name: u.Name}
	ids := make([]uint32, 0, len(t.model.channels))
	for id := range t.model.channels {
		ids = append(ids, id)
	}
	t.askPermissions(ids...)
	t.moveBar.title.SetText(fmt.Sprintf(i18n.Tr("Move %s"), u.Name))
	t.moveBar.root.SetVisible(true)
	t.watchMoveClicks()
	t.refreshMoveMarks()
	if r, ok := t.channelRows[u.Channel]; ok {
		// TRANSLATORS: Said by screen readers when moving a user starts;
		// %s is the user's name, the hint's parts follow.
		announce(r.root, fmt.Sprintf(i18n.Tr("Moving %s."), u.Name)+" "+strings.Join(moveHintParts(), ", ")+".")
		r.root.GrabFocus()
	}
}

// endMove ends choosing the channel; the rows lose their marks.
func (t *Tree) endMove() {
	m := t.moving
	if m == nil {
		return
	}
	t.moving = nil
	if m.click != nil && m.root != nil {
		m.root.RemoveController(m.click)
	}
	t.moveBar.root.SetVisible(false)
	t.refreshMoveMarks()
}

// cancelMove ends choosing the channel without moving; back gives the
// focus back to the user's row, if the focus is in the tree.
func (t *Tree) cancelMove(back bool) {
	m := t.moving
	if m == nil {
		return
	}
	t.endMove()
	row := t.focusInTree()
	if back {
		if r, ok := t.userRows[m.session]; ok && t.focusInTreeOrNone() {
			row = r.root
			r.root.GrabFocus()
		}
	}
	if row != nil {
		// TRANSLATORS: Said by screen readers when moving a user is
		// cancelled.
		announce(row, i18n.Tr("Moving cancelled"))
	}
}

// commitMove moves the user into channel ch (Enter or a double-click).
func (t *Tree) commitMove(ch uint32) {
	m := t.moving
	if m == nil {
		return
	}
	r, ok := t.channelRows[ch]
	if !ok {
		return
	}
	switch t.moveMarkFor(ch) {
	case moveBlocked:
		// TRANSLATORS: Said by screen readers when Enter is pressed on a
		// channel the user cannot be moved to.
		announce(r.root, i18n.Tr("locked"))
		return
	case moveCurrent:
		t.endMove()
		if u, ok := t.userRows[m.session]; ok {
			u.root.GrabFocus()
			// TRANSLATORS: Said by screen readers when Enter is pressed on
			// the channel the user being moved is in already.
			announce(u.root, i18n.Tr("Not moved"))
		}
		return
	}
	session := m.session
	t.endMove()
	if session == t.model.self {
		// Like a double click on the channel (asks for a password where
		// one is needed).
		t.b.Emit(bus.ChannelJoinRequested{ChannelID: ch})
	} else {
		t.b.Emit(bus.UserMoveRequested{Session: session, ChannelID: ch, ToChannel: true})
	}
	w := &moveWaiting{session: session, channel: ch}
	w.timer = glib.TimeoutAdd(moveAnswerWaitMs, func() bool {
		if t.moveWait == w {
			t.moveWait = nil
			t.focusMovedUser(session, false)
		}
		return false
	})
	t.moveWait = w
}

// stopMoveWait stops waiting for the server's answer to a move.
func (t *Tree) stopMoveWait() {
	if w := t.moveWait; w != nil {
		t.moveWait = nil
		glib.SourceRemove(w.timer)
	}
}

// focusMovedUser gives the focus to the user's row after a move, unless
// the focus is outside the tree (a dialog asks for a password, say).
func (t *Tree) focusMovedUser(session uint32, moved bool) {
	u, ok := t.model.users[session]
	if !ok {
		return
	}
	if moved {
		t.model.openTo(u.Channel)
		t.rebuildPending = true
		t.flushRebuild()
	}
	r, ok := t.userRows[session]
	if !ok || !t.focusInTreeOrNone() {
		return
	}
	r.root.GrabFocus()
	if moved {
		name := u.Name
		if n, ok := t.model.channels[u.Channel]; ok {
			// TRANSLATORS: Said by screen readers after a user was moved:
			// the user's name, then the channel's.
			announce(r.root, fmt.Sprintf(i18n.Tr("%[1]s moved to %[2]s"), name, n.info.Name))
		}
	} else {
		announce(r.root, i18n.Tr("Not moved"))
	}
}

// moveSeen follows changes while a user is being moved or a move waits
// for the server: the user leaving ends it, the user arriving in the
// chosen channel gets the focus.
func (t *Tree) moveSeen(ev bus.Event) {
	switch e := ev.(type) {
	case bus.Disconnected:
		t.stopMoveWait()
		t.endMove()
		return
	case bus.UserRemoved:
		if w := t.moveWait; w != nil && w.session == e.Session {
			t.stopMoveWait()
		}
		if m := t.moving; m != nil && m.session == e.Session {
			name := m.name
			t.endMove()
			if row := t.focusInTree(); row != nil {
				// TRANSLATORS: Said by screen readers when the user being
				// moved leaves the server; %s is the user's name.
				announce(row, fmt.Sprintf(i18n.Tr("%s left the server, moving cancelled"), name))
			}
			return
		}
	}
	if w := t.moveWait; w != nil {
		if u, ok := t.model.users[w.session]; ok && u.Channel == w.channel {
			t.stopMoveWait()
			t.focusMovedUser(w.session, true)
		}
	}
	t.refreshMoveMarks()
}

// moveMarkFor is what channel ch is for the user being moved.
func (t *Tree) moveMarkFor(ch uint32) moveMark {
	m := t.moving
	if m == nil {
		return moveNone
	}
	u, ok := t.model.users[m.session]
	if !ok {
		return moveNone
	}
	if u.Channel == ch {
		return moveCurrent
	}
	switch dropTarget(t.model, m.session, ch) {
	case dropYes:
		return moveYes
	case dropMaybe:
		return moveMaybe
	}
	return moveBlocked
}

// refreshMoveMarks shows on every row what it is for the move (nothing
// while no user is being moved). Rows a rebuild made new get theirs here
// too; a focus that ended on a user's row goes to that user's channel.
func (t *Tree) refreshMoveMarks() {
	for id, r := range t.channelRows {
		r.setMove(t.moveMarkFor(id))
	}
	for session, r := range t.userRows {
		r.setMoving(t.moving != nil && session == t.moving.session)
	}
	// "Double-click to join" is not what a double-click does now.
	t.setRowTooltips(t.moving == nil && t.drag == nil)
	if t.moving == nil {
		return
	}
	if row := t.focusInTree(); row != nil {
		if id, ok := t.rowIDOf(row); ok && (id.user || id.listener) {
			if r, ok := t.channelRows[t.channelOf(id)]; ok {
				r.root.GrabFocus()
			}
		}
	}
}

// moveKey handles a key while a user is being moved; ok false leaves the
// key to the tree's usual handling.
func (t *Tree) moveKey(keyval uint, mods gdk.ModifierType) (handled, ok bool) {
	switch keyval {
	case gdk.KEY_Escape:
		t.cancelMove(true)
		return true, true
	case gdk.KEY_Return, gdk.KEY_KP_Enter, gdk.KEY_ISO_Enter:
		if mods != 0 {
			return false, false
		}
		if id, ok := t.focusedChannel(); ok {
			t.commitMove(id)
		}
		return true, true
	case gdk.KEY_space, gdk.KEY_KP_Space:
		return true, true
	}
	if mods != 0 {
		return false, false
	}
	switch keyval {
	case gdk.KEY_Up, gdk.KEY_KP_Up:
		t.stepChannel(-1)
	case gdk.KEY_Down, gdk.KEY_KP_Down:
		t.stepChannel(1)
	case gdk.KEY_Home, gdk.KEY_KP_Home:
		t.edgeChannel(false)
	case gdk.KEY_End, gdk.KEY_KP_End:
		t.edgeChannel(true)
	case gdk.KEY_Page_Up, gdk.KEY_KP_Page_Up, gdk.KEY_Page_Down, gdk.KEY_KP_Page_Down:
		count := 1
		if keyval == gdk.KEY_Page_Up || keyval == gdk.KEY_KP_Page_Up {
			count = -1
		}
		coreglib.BaseObject(t.list).Emit("move-cursor", gtk.MovementPages, count, false, true)
		t.refreshMoveMarks() // a user's row gives the focus to its channel
	case gdk.KEY_Right, gdk.KEY_KP_Right, gdk.KEY_Left, gdk.KEY_KP_Left:
		in := keyval == gdk.KEY_Right || keyval == gdk.KEY_KP_Right
		if t.list.Direction() == gtk.TextDirRTL {
			in = !in
		}
		if !in {
			return false, false // close, or go to the parent: channels only
		}
		t.moveIn()
	default:
		return false, false
	}
	return true, true
}

// focusedChannel is the channel whose row has the focus.
func (t *Tree) focusedChannel() (uint32, bool) {
	row := t.focusInTree()
	if row == nil {
		return 0, false
	}
	id, ok := t.rowIDOf(row)
	if !ok || id.user || id.listener {
		return 0, false
	}
	return id.id, true
}

// channelRowsInOrder are the channels' rows as the list shows them.
func (t *Tree) channelRowsInOrder() []*gtk.ListBoxRow {
	var rows []*gtk.ListBoxRow
	for _, id := range t.listOrder() {
		if id.user || id.listener {
			continue
		}
		if r, ok := t.channelRows[id.id]; ok {
			rows = append(rows, r.root)
		}
	}
	return rows
}

// stepChannel moves the focus to the next (step 1) or previous (-1)
// channel row, over the users' rows.
func (t *Tree) stepChannel(step int) {
	rows := t.channelRowsInOrder()
	focus := t.focusInTree()
	for i, r := range rows {
		if sameRow(r, focus) {
			if j := i + step; j >= 0 && j < len(rows) {
				rows[j].GrabFocus()
			}
			return
		}
	}
}

// edgeChannel moves the focus to the first or last channel row.
func (t *Tree) edgeChannel(last bool) {
	rows := t.channelRowsInOrder()
	if len(rows) == 0 {
		return
	}
	if last {
		rows[len(rows)-1].GrabFocus()
	} else {
		rows[0].GrabFocus()
	}
}

// moveIn opens the focused channel, or on an open one moves the focus to
// its first sub-channel (over its users); without one nothing happens.
func (t *Tree) moveIn() {
	id, ok := t.focusedChannel()
	if !ok {
		return
	}
	n, ok := t.model.channels[id]
	if !ok {
		return
	}
	hasContent := len(n.children) > 0 || len(n.users) > 0 || len(n.listeners) > 0
	switch {
	case hasContent && !n.expanded:
		t.setExpanded(id, true)
	case len(n.children) > 0:
		rows := t.channelRowsInOrder()
		for i, r := range rows {
			if sameRow(r, t.channelRows[id].root) && i+1 < len(rows) {
				next, ok := t.rowIDOf(rows[i+1])
				if ok && t.model.parentOf(next.id) == id {
					rows[i+1].GrabFocus()
				}
				return
			}
		}
	}
}

// focusInTree is the list's row that has the focus (nil if none has).
func (t *Tree) focusInTree() *gtk.ListBoxRow {
	root := t.list.Root()
	if root == nil {
		return nil
	}
	return focusedRow(root.Focus(), t.list)
}

// focusInTreeOrNone reports whether the focus is in the tree or nowhere,
// so taking it does not pull it out of a dialog or the chat.
func (t *Tree) focusInTreeOrNone() bool {
	root := t.list.Root()
	if root == nil {
		return false
	}
	f := root.Focus()
	return f == nil || gtk.BaseWidget(f).IsAncestor(t.outer) || t.focusInTree() != nil
}

// moveFocusMoved cancels the move when the focus went outside the tree
// (the list and the bar below it).
func (t *Tree) moveFocusMoved() {
	if t.moving == nil || t.focusRoot == nil {
		return
	}
	f := t.focusRoot.Focus()
	if f == nil || gtk.BaseWidget(f).IsAncestor(t.outer) {
		return
	}
	t.cancelMove(false)
}

// watchMoveClicks cancels the move on a click outside the tree.
func (t *Tree) watchMoveClicks() {
	root := t.list.Root()
	if root == nil || t.moving == nil {
		return
	}
	w := gtk.BaseWidget(root)
	click := gtk.NewGestureClick()
	click.SetButton(0)
	click.SetPropagationPhase(gtk.PhaseCapture)
	click.ConnectPressed(func(_ int, x, y float64) {
		picked := w.Pick(x, y, gtk.PickDefault)
		if picked != nil && gtk.BaseWidget(picked).IsAncestor(t.outer) {
			return
		}
		// The click goes on to what it was for.
		glib.IdleAdd(func() { t.cancelMove(false) })
	})
	w.AddController(click)
	t.moving.click, t.moving.root = click, w
}
