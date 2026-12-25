package channeltree

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/movebar"
)

// Users are moved without dragging as well: "Move…" in a user's menu
// starts choosing the target channel in the list. The arrow keys then step
// only over channels (Right and Left open and close them as usual), a click
// picks one, Enter moves the user into it, Escape cancels. The bar below
// the list says so and has buttons for the same. Channels the user cannot be
// moved to (the same checks as for dragging, see dropTarget) stay reachable,
// to open them and reach their sub-channels, but are marked, and Enter and
// Done do nothing there; on the user's own channel they end without moving.
// A click outside the tree, the focus going elsewhere, a context menu or a
// drag cancels.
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

// moving is the user being moved.
type moving struct {
	session uint32
	user    bus.UserRef
	name    string // the user's name, for when they left
	target  uint32 // the channel picked so far
	stop    func() // ends the watch for the user turning to something else
}

// moveWaiting is a move sent to the server whose answer the focus waits
// for.
type moveWaiting struct {
	session, channel uint32
	timer            glib.SourceHandle
}

// moveHintParts are the parts of the bar's hint.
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

// startMove starts choosing the channel to move user to: the focus goes
// to the user's channel.
func (t *Tree) startMove(user bus.UserRef) {
	session := user.Session
	if t.moving != nil {
		t.endMove()
	}
	t.stopMoveWait()
	u, ok := t.model.users[session]
	if !ok || u.Ref() != user || t.drag != nil || !canDragUser(t.model, session) {
		return
	}
	if _, shown := t.channelRows[u.Channel]; !shown {
		t.model.openTo(t.model.parentOf(u.Channel))
		t.rebuildPending = true
	}
	t.flushRebuild()
	t.moving = &moving{session: session, user: u.Ref(), name: u.Name, target: u.Channel}
	ids := make([]uint32, 0, len(t.model.channels))
	for id := range t.model.channels {
		ids = append(ids, id)
	}
	t.askPermissions(ids...)
	t.moveBar.Show(fmt.Sprintf(i18n.Tr("Move %s"), u.Name))
	t.moving.stop = movebar.Outside(t.list, func(w gtk.Widgetter) bool {
		return gtk.BaseWidget(w).IsAncestor(t.outer)
	}, func() { t.cancelMove(false) })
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
	m.stop()
	t.moveBar.Hide()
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

// commitMove moves the user into channel ch (Enter, Done or a
// double-click).
func (t *Tree) commitMove(ch uint32) {
	m := t.moving
	if m == nil {
		return
	}
	r, ok := t.channelRows[ch]
	if !ok {
		return
	}
	if t.moveBar.HasFocus() { // it goes with the bar
		r.root.GrabFocus()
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
	session, user := m.session, m.user
	t.endMove()
	if session == t.model.self {
		// Like a double click on the channel (asks for a password where
		// one is needed).
		t.b.Emit(bus.ChannelJoinRequested{ChannelRef: t.model.channelRef(ch)})
	} else {
		t.b.Emit(bus.UserMoveRequested{UserRef: user, ChannelRef: t.model.channelRef(ch), ToChannel: true})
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
	t.showMoveTarget()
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

// moveStep and moveDone are the bar's arrows and its Done button.
func (t *Tree) moveStep(step int) {
	if t.moving != nil {
		t.stepChannel(step)
	}
}

func (t *Tree) moveDone() {
	if t.moving != nil {
		t.commitMove(t.moving.target)
	}
}

// moveBarKey handles the keys that work in the list and on the bar's
// buttons alike.
func (t *Tree) moveBarKey(keyval uint, mods gdk.ModifierType) bool {
	if t.moving == nil {
		return false
	}
	if keyval == gdk.KEY_Escape {
		t.cancelMove(true)
		return true
	}
	return t.moveBar.Tab(keyval, mods, t.focusMoveTarget)
}

// focusMoveTarget gives the target's row the focus.
func (t *Tree) focusMoveTarget() {
	if r, ok := t.channelRows[t.moving.target]; ok {
		r.root.GrabFocus()
	}
}

// pickTarget makes channel ch the target while a user is being moved.
func (t *Tree) pickTarget(ch uint32) {
	if t.moving != nil && t.moving.target != ch {
		t.moving.target = ch
		t.showMoveTarget()
	}
}

// showMoveTarget marks the target's row, and turns off the bar's buttons
// that do nothing from there: an arrow at the end of the list, Done on a
// channel the user cannot be moved to. A target in a closed channel gives
// way to the closest one above it that shows, a removed one to the user's
// channel.
func (t *Tree) showMoveTarget() {
	m := t.moving
	if m != nil {
		if _, there := t.model.channels[m.target]; !there {
			m.target = t.model.users[m.session].Channel
		}
		for range t.model.channels {
			if _, shown := t.channelRows[m.target]; shown {
				break
			}
			m.target = t.model.parentOf(m.target)
		}
	}
	for id, r := range t.channelRows {
		setClass(r.root, "move-target", m != nil && id == m.target)
	}
	if m == nil {
		return
	}
	at, n := t.targetPlace()
	t.moveBar.SetEnds(at <= 0, at < 0 || at == n-1, t.focusMoveTarget)
	t.moveBar.SetDone(at >= 0 && t.moveMarkFor(m.target) != moveBlocked, t.focusMoveTarget)
}

// targetPlace is the target's place among the n channels shown (-1: none).
func (t *Tree) targetPlace() (at, n int) {
	rows := t.channelRowsInOrder()
	r, ok := t.channelRows[t.moving.target]
	if !ok {
		return -1, len(rows)
	}
	return slices.IndexFunc(rows, func(row *gtk.ListBoxRow) bool { return sameRow(row, r.root) }), len(rows)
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
		t.commitMove(t.moving.target)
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
// channel row, over the users' rows. On a button of the bar the focus
// stays: then only the target moves on, and is said.
func (t *Tree) stepChannel(step int) {
	at, n := t.targetPlace()
	if at < 0 || at+step < 0 || at+step >= n {
		return
	}
	row := t.channelRowsInOrder()[at+step]
	if !t.moveBar.HasFocus() {
		row.GrabFocus()
		return
	}
	id, ok := t.rowIDOf(row)
	if !ok {
		return
	}
	t.pickTarget(id.id)
	movebar.Reveal(t.root, func() gtk.Widgetter {
		if t.moving != nil {
			if r, ok := t.channelRows[t.moving.target]; ok {
				return r.root
			}
		}
		return nil
	})
	text := t.channelRows[id.id].text
	announce(row, text.name+", "+text.desc)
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
	case hasContent && !t.model.isOpen(id):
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
