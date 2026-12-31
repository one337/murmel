package channeltree

import (
	"context"
	"sort"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/admin"
	"github.com/one337/murmel/internal/ui/avatars"
	"github.com/one337/murmel/internal/ui/movebar"
	"github.com/one337/murmel/internal/ui/rowmenu"
)

// Tree is the sidebar channel/user hierarchy widget. It subscribes to bus
// events, maintains an incremental treeModel, and displays the hierarchy in a
// gtk.ListBox (one row per visible entry in depth-first order).
//
// When the user activates a channel row (double-click or Enter) it emits
// bus.ChannelJoinRequested. A click on a row and activating a user row
// emit bus.ChatTargetChanged and mark that row (see markTarget); moving the
// keyboard focus marks nothing (see onKey).
// Construct on the main loop; ctx tears the subscriptions down.
type Tree struct {
	// outer holds root and below it the bar shown while a user is being
	// moved with the keyboard (moveBar, see move.go).
	outer *gtk.Box
	// search is the row above root to search the list with.
	search *searchRow
	parked parkedRows
	// round asks for the permissions the filter needs.
	round permissionRound
	root  *gtk.ScrolledWindow
	list  *gtk.ListBox

	model        *treeModel
	channelRows  map[uint32]*channelRowWidgets
	userRows     map[uint32]*userRowWidgets
	listenerRows map[listenerKey]*listenerRowWidgets

	b      *bus.Bus
	parent gtk.Widgetter // dialog parent for admin actions

	// overview is how channel rows sum up who is in them; overviewWidth
	// the width of the list the avatar limits were chosen for.
	overview      overviewMode
	overviewWidth int
	// lines is whether the rows show tree lines; linesMade, whether any
	// row has made its lines' area (which then has to be hidden).
	lines, linesMade bool

	// menuRefresh re-evaluates the open context menu's entries (nil when
	// no menu is shown); menu is that menu and whose it is.
	menuRefresh func()
	menu        *openMenu

	// unread counts of private conversations (by session) and of the
	// channel chat, kept across row rebuilds.
	unread        map[uint32]int
	channelUnread int

	// avatars decodes the users' avatars (shared with the chat).
	avatars *avatars.Cache

	// drag is the user being dragged into another channel (nil otherwise);
	// permAsked lists the channels whose permissions were asked for since
	// connecting.
	drag      *treeDrag
	permAsked map[uint32]bool
	// moving is the user being moved with the keyboard (nil otherwise);
	// moveWait, a move sent to the server whose answer the focus waits
	// for (see move.go).
	moving   *moving
	moveWait *moveWaiting
	moveBar  *movebar.Bar

	// localAudio is the volume and mute set for oneself, by session.
	localAudio map[uint32]localAudio
	// listenVolumes is the volume of channels one listens in on that do
	// not play at 100 %, by channel.
	listenVolumes map[uint32]float64

	// rebuildPending marks a structural change the list does not show yet;
	// rebuildScheduled, that a batched rebuild is queued on the main loop.
	// lastRebuild is when the list was last rebuilt.
	rebuildPending   bool
	rebuildScheduled bool
	lastRebuild      time.Time

	// target is the row marked as the chat target: the row last clicked
	// or activated (hasTarget false if none, or if its row went).
	target    rowID
	hasTarget bool
	// lastFocus is the row that last had the keyboard focus (hasLastFocus
	// false if none since connecting): Tab and Shift+Tab enter the list
	// there (see setEntryRow).
	lastFocus    rowID
	hasLastFocus bool
	// focusWatch follows the window's focus while the list is realized.
	focusWatch coreglib.SignalHandle
	focusRoot  *gtk.Root
	// handlePressed is set while a mouse button is down on a drag handle.
	// A rebuild may take out the row under it and break the drag that may
	// follow, so it waits (like during a drag and while a menu is open).
	handlePressed bool
	// holdScroll keeps the list at heldScroll after a rebuild until the
	// new rows have a size (see keepHeldScroll).
	holdScroll bool
	heldScroll float64
	// anchor is waiting for the new rows' layout to put the anchor row
	// back where it was on screen (see anchorAfterLayout).
	anchor *pendingAnchor
	// revealSelf: one's own channel changed; the next rebuild scrolls
	// one's own row into view.
	revealSelf bool
	// replaceAll: connected or disconnected; the next rebuild replaces
	// every row.
	replaceAll bool
	// releasing counts the widgets of replaced rows not freed yet;
	// releaseRound, the garbage collections run for them, releaseIdle
	// those since the last one was freed (see release).
	releasing    int
	releaseGen   int
	releaseRound int
	releaseLeft  int
	releaseIdle  int
}

// openMenu is the shown context menu and the row it belongs to.
type openMenu struct {
	popover *gtk.PopoverMenu
	row     rowID
	// keyboard: opened with the Menu key or Shift+F10; the focus goes
	// back to the row when it closes.
	keyboard bool
}

// rebuildInterval is the least time between two batched rebuilds:
// structural changes that arrive closer together (20 users leaving at
// once, or one after another) are shown by one rebuild.
const rebuildInterval = 100 * time.Millisecond

// localAudio is one user's volume (0..2, 1 = 100 %) and mute for oneself.
type localAudio struct {
	volume float64
	muted  bool
}

// listenVolumeOf is the volume of channel ch one listens in on (1 = 100 %).
func (t *Tree) listenVolumeOf(ch uint32) float64 {
	if v, ok := t.listenVolumes[ch]; ok {
		return v
	}
	return 1
}

// localAudioOf is the volume and mute one set for session. One's own
// session shows none: there they have no effect. A value remembered for
// this account (for example seen as another user) stays stored.
func (t *Tree) localAudioOf(session uint32) localAudio {
	if a, ok := t.localAudio[session]; ok && session != t.model.self {
		return a
	}
	return localAudio{volume: 1}
}

// NewTree builds the tree widget and subscribes to the bus. parent is the
// application window used as the transient parent for admin dialogs.
func NewTree(ctx context.Context, b *bus.Bus, parent gtk.Widgetter) *Tree {
	t := &Tree{
		model:        newTreeModel(),
		channelRows:  map[uint32]*channelRowWidgets{},
		userRows:     map[uint32]*userRowWidgets{},
		listenerRows: map[listenerKey]*listenerRowWidgets{},
		parked:       newParkedRows(),
		b:            b,
		parent:       parent,
		overview:     overviewSubtree,
		avatars:      avatars.New(ctx, b),
	}

	// Assistive technologies know the list as a tree (the rows tell their
	// level); the role can only be given when the list is created.
	ui := gtk.NewBuilderFromString(`<interface><object class="GtkListBox" id="list">
<property name="accessible-role">tree</property></object></interface>`)
	t.list = ui.GetObject("list").Cast().(*gtk.ListBox)
	// The sidebar has no visible heading for the list to refer to.
	t.list.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		// TRANSLATORS: Name of the channel list for screen readers.
		[]coreglib.Value{*coreglib.NewValue(i18n.Tr("Channels"))})
	// The list selects nothing itself: it would select every row the
	// keyboard focus moves to. The tree marks the chat target instead.
	t.list.SetSelectionMode(gtk.SelectionNone)
	t.list.AddCSSClass("navigation-sidebar")
	// A single click picks the chat target; double-click (or Enter) joins.
	t.list.SetActivateOnSingleClick(false)
	// The list is one stop for Tab and Shift+Tab: they leave it from any
	// row (the arrow keys move between rows). gotk4 has no setter for it.
	t.list.SetObjectProperty("tab-behavior", gtk.ListTabItem)
	t.list.ConnectRealize(t.watchFocus)
	t.list.ConnectUnrealize(t.unwatchFocus)
	placeholder := gtk.NewLabel(i18n.Tr("Not connected"))
	placeholder.AddCSSClass("dimmed")
	t.list.SetPlaceholder(placeholder)
	t.list.ConnectRowActivated(func(row *gtk.ListBoxRow) { t.onActivate(row) })
	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(keyval, keycode uint, state gdk.ModifierType) bool {
		return t.onKey(keyval, keycode, state) || t.moving == nil && t.typeToSearch(keys, keyval, state&gtk.AcceleratorGetDefaultModMask())
	})
	t.list.AddController(keys)

	t.root = gtk.NewScrolledWindow()
	t.root.SetChild(t.list)
	t.root.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	t.root.SetVExpand(true)
	t.autoScrollOnDrag()
	t.root.VAdjustment().ConnectValueChanged(t.keepHeldScroll)
	// The list's width decides how many avatars a channel row shows.
	coreglib.BaseObject(t.root.HAdjustment()).NotifyProperty("page-size", t.onListWidth)

	t.moveBar = movebar.New(moveHintParts(), movebar.Buttons{
		UpName:   i18n.Tr("Previous channel"),
		DownName: i18n.Tr("Next channel"),
		Up:       func() { t.moveStep(-1) },
		Down:     func() { t.moveStep(1) },
		Cancel:   func() { t.cancelMove(true) },
		Done:     t.moveDone,
	})
	t.outer = gtk.NewBox(gtk.OrientationVertical, 0)
	t.search = t.newSearchRow()
	t.outer.Append(t.search.row)
	t.outer.Append(t.search.none)
	t.outer.Append(t.root)
	t.outer.Append(t.moveBar.Widget())
	// While a user is moved, Escape cancels from the bar's buttons too, and
	// Tab goes round between the list and the bar.
	barKeys := gtk.NewEventControllerKey()
	barKeys.SetPropagationPhase(gtk.PhaseCapture)
	barKeys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		return t.moveBarKey(keyval, state&gtk.AcceleratorGetDefaultModMask())
	})
	t.outer.AddController(barKeys)

	t.subscribe(ctx)
	return t
}

// Root returns the top-level widget for the window's sidebar slot.
func (t *Tree) Root() gtk.Widgetter { return t.outer }

func (t *Tree) subscribe(ctx context.Context) {
	bus.SubscribeCtx(ctx, t.b, func(ev bus.Connected) { t.handle(ev) })
	bus.SubscribeCtx(ctx, t.b, func(ev bus.Disconnected) { t.handle(ev) })
	bus.SubscribeCtx(ctx, t.b, func(ev bus.ChannelAdded) { t.handle(ev) })
	bus.SubscribeCtx(ctx, t.b, func(ev bus.ChannelRemoved) { t.handle(ev) })
	bus.SubscribeCtx(ctx, t.b, func(ev bus.ChannelUpdated) { t.handle(ev) })
	bus.SubscribeCtx(ctx, t.b, func(ev bus.UserAdded) { t.handle(ev) })
	bus.SubscribeCtx(ctx, t.b, func(ev bus.UserRemoved) { t.handle(ev) })
	bus.SubscribeCtx(ctx, t.b, func(ev bus.UserUpdated) { t.handle(ev) })
	bus.SubscribeCtx(ctx, t.b, func(ev bus.VoiceActivity) { t.handle(ev) })
	bus.SubscribeCtx(ctx, t.b, func(bus.Connected) { t.permAsked = nil })
	bus.SubscribeCtx(ctx, t.b, func(ev bus.ChannelStepRequested) {
		if id, ok := channelStep(t.model, ev.Delta); ok {
			t.b.Emit(bus.ChannelJoinRequested{ChannelRef: t.model.channelRef(id)})
		}
	})
	// Selected as after a double-click; the chat shows the channel already.
	bus.SubscribeCtx(ctx, t.b, func(ev bus.LinkFollowed) { t.markTarget(rowID{id: ev.ChannelID}) })
	bus.SubscribeCtx(ctx, t.b, func(ev bus.UserLocalAudioChanged) {
		if t.localAudio == nil {
			t.localAudio = map[uint32]localAudio{}
		}
		t.localAudio[ev.Session] = localAudio{volume: ev.Volume, muted: ev.Muted}
		if r, ok := t.userRows[ev.Session]; ok {
			r.setLocalAudio(t.localAudioOf(ev.Session))
		}
	})
	bus.SubscribeCtx(ctx, t.b, func(ev bus.ListeningVolumesChanged) {
		t.listenVolumes = ev.Volumes
		for k, r := range t.listenerRows {
			r.setVolume(t.listenVolumeOf(k.channel))
		}
	})
	bus.SubscribeCtx(ctx, t.b, func(bus.Disconnected) {
		t.hasLastFocus = false
		t.permAsked = nil
		t.localAudio = nil
		t.listenVolumes = nil
		t.unread, t.channelUnread = nil, 0
	})
	bus.SubscribeCtx(ctx, t.b, func(ev bus.UnreadChanged) {
		if ev.Session == 0 {
			t.channelUnread = ev.Count
		} else {
			if t.unread == nil {
				t.unread = map[uint32]int{}
			}
			t.unread[ev.Session] = ev.Count
		}
		t.applyUnread()
	})
}

// applyUnread shows the unread badges: per user for private messages, on
// the local user's channel for the channel chat.
func (t *Tree) applyUnread() {
	for session, r := range t.userRows {
		r.setUnread(t.unread[session])
	}
	self := t.model.users[t.model.self].Channel
	for id, r := range t.channelRows {
		n := 0
		if id == self && t.model.self != 0 {
			n = t.channelUnread
		}
		r.setUnread(n)
	}
}

// handle folds one event into the model: if the model signals a structural
// change (insert/remove/move) the entire list is rebuilt, batched with the
// other structural changes of the moment (see scheduleRebuild); otherwise
// only the directly affected row widget is refreshed.
func (t *Tree) handle(ev bus.Event) {
	had, from := t.model.hasSelf(), t.model.selfChannel()
	switch ev.(type) {
	case bus.Connected, bus.Disconnected:
		t.replaceAll = true
		t.search.entry.SetText("")
	}
	structural := t.model.apply(ev)
	if t.model.narrowed() && !structural {
		// What changed may bring a channel or a person into the list or
		// take it out.
		switch ev.(type) {
		case bus.ChannelUpdated, bus.UserUpdated:
			t.scheduleRebuild()
		}
	}
	if structural {
		// One's own channel changed (one moved or was moved): the next
		// rebuild opens it and shows one's own row.
		if had && t.model.hasSelf() && t.model.selfChannel() != from {
			t.model.openTo(t.model.selfChannel())
			t.revealSelf = true
		}
		t.scheduleRebuild()
	} else {
		t.updateInPlace(ev)
	}
	if t.menuRefresh != nil {
		t.menuRefresh()
	}
	t.askForFilter()
	t.closeOrphanedMenu()
	if t.moving != nil || t.moveWait != nil {
		t.moveSeen(ev)
	}
}

// closeOrphanedMenu closes the open context menu when the user or channel
// it is for is gone; the rebuild waiting for it then runs.
func (t *Tree) closeOrphanedMenu() {
	m := t.menu
	if m == nil {
		return
	}
	gone := false
	switch {
	case m.row.listener:
		gone = !t.model.isListening(m.row.id, m.row.channel)
	case m.row.user:
		_, ok := t.model.users[m.row.id]
		gone = !ok
	default:
		_, ok := t.model.channels[m.row.id]
		gone = !ok
	}
	if gone {
		m.popover.Popdown()
	}
}

// scheduleRebuild queues one rebuild for all structural changes until it
// runs. It runs after the events already waiting on the main loop (the bus
// delivers each event in its own idle callback), and no sooner than
// rebuildInterval after the last rebuild. Until then the rows show the
// state before the change; whatever acts on them checks the model, and the
// context menus catch up first (flushRebuild).
func (t *Tree) scheduleRebuild() {
	t.rebuildPending = true
	if t.rebuildScheduled {
		return
	}
	t.rebuildScheduled = true
	run := func() bool {
		t.rebuildScheduled = false
		t.flushRebuild()
		return false
	}
	if wait := rebuildInterval - time.Since(t.lastRebuild); wait > 0 {
		glib.TimeoutAdd(uint(wait.Milliseconds())+1, run) //nolint:gosec // 0 < wait <= rebuildInterval
	} else {
		glib.IdleAdd(run)
	}
}

// flushRebuild shows a pending structural change now. A rebuild may take
// out or replace the row a drag, a press on a handle (which may start a
// drag) or an open context menu (attached to its row) depends on, so it
// waits until the drop, the release of the button or the menu closing.
func (t *Tree) flushRebuild() {
	if !t.rebuildPending || t.handlePressed || t.menu != nil {
		return
	}
	if t.drag != nil {
		t.drag.pendingRebuild = true
		t.rebuildPending = false
		return
	}
	t.rebuild()
}

// rebuild brings the rows in line with the model's walk order. Rows that
// stay keep their widgets, and with them the focus and what assistive
// technologies were told: a user coming or going elsewhere does not touch
// the focused row. Rows that went are removed, new ones are inserted at
// their place, and rows that moved are taken out and put back at their new
// place (all but the longest run that is still in order). After connecting
// or disconnecting every row is replaced: the same session or channel ID
// may then be someone or something else. Focus, chat target mark and what
// is on screen are kept as before (see restoreListState).
func (t *Tree) rebuild() {
	t.rebuildPending = false
	defer func() { t.lastRebuild = time.Now() }()
	state := t.saveListState()

	entries := t.listEntries()
	want := make(map[rowID]int, len(entries))
	for i, e := range entries {
		want[e.rowID()] = i
	}
	visible := make(map[rowID]bool, len(entries))
	for _, e := range t.model.walk() {
		visible[e.rowID()] = true
	}
	var kept []rowID
	var keptAt []int
	var gone []gtk.Widgetter
	release := t.replaceAll
	for _, id := range t.allRows() {
		if i, ok := want[id]; ok && !t.replaceAll {
			kept = append(kept, id)
			keptAt = append(keptAt, i)
			continue
		}
		if t.parkedRow(id) != nil {
			t.unpark(id)
			release = true
		}
		gone = append(gone, t.removeRow(id))
	}
	t.replaceAll = false
	if release {
		t.release(gone)
	}
	inPlace := make(map[rowID]bool, len(kept))
	for k, stays := range inOrder(keptAt) {
		if stays {
			inPlace[kept[k]] = true
			continue
		}
		if t.parkedRow(kept[k]) != nil {
			t.unpark(kept[k])
		}
		t.list.Remove(t.rowFor(kept[k]))
	}
	// The rows still in the list are in the order of the entries: each entry
	// is either the next of them or is inserted before it.
	at := 0
	for _, e := range entries {
		id := e.rowID()
		row, parked := t.rowFor(id), t.parkedRow(id) != nil
		switch {
		case row == nil && !parked && !visible[id]:
			continue // not built yet
		case row == nil && !parked:
			t.list.Insert(t.newRowFor(e), at)
		case !inPlace[id]:
			t.list.Insert(row, at)
		}
		at++
		if !visible[id] {
			if !parked {
				t.park(id)
			}
			continue
		}
		if parked {
			t.unpark(id)
		}
		t.refreshRow(e)
	}
	t.refreshDragHandles()
	t.refreshLines()
	t.refreshSelfBelow()
	t.refreshNoEntry()
	t.applyUnread()
	t.refreshFound()
	t.restoreListState(state)
	t.showFound()
	if t.moving != nil {
		t.refreshMoveMarks()
	}
	t.buildAhead()
}

// rowID names the row of a walk entry.
func (e entry) rowID() rowID {
	if e.kind == entryListener {
		return listenerRowID(e.id, e.channel)
	}
	return rowID{user: e.kind != entryChannel, id: e.id}
}

// listOrder lists the visible rows in the order the list shows them.
func (t *Tree) listOrder() []rowID { return t.inListOrder(t.rowIdentities()) }

func (t *Tree) inListOrder(ids map[uintptr]rowID) []rowID {
	order := make([]rowID, 0, len(ids))
	for c := t.list.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if id, ok := ids[coreglib.BaseObject(c).Native()]; ok {
			order = append(order, id)
		}
	}
	return order
}

// removeRow takes a row out of the list and forgets it; it returns the row.
func (t *Tree) removeRow(id rowID) gtk.Widgetter {
	if id.listener {
		k := listenerKey{id.id, id.channel}
		r := t.listenerRows[k]
		t.list.Remove(r.root)
		delete(t.listenerRows, k)
		return r.name
	}
	if id.user {
		r := t.userRows[id.id]
		t.list.Remove(r.root)
		delete(t.userRows, id.id)
		return r.handle
	}
	r := t.channelRows[id.id]
	t.list.Remove(r.root)
	delete(t.channelRows, id.id)
	return r.name
}

// takeOut removes a row, or hides it while the search row is shown.
func (t *Tree) takeOut(id rowID) {
	if t.parking() {
		t.park(id)
	} else {
		t.removeRow(id)
	}
}

// refreshRow brings a row's indent and state in line with the model (a
// no-op where nothing changed). A kept row may have missed changes that
// came with a move, e.g. being suppressed in the new channel.
func (t *Tree) refreshRow(e entry) {
	if e.kind == entryListener {
		r := t.listenerRows[listenerKey{e.id, e.channel}]
		r.setDepth(e.depth - 1)
		if u, ok := t.model.users[e.id]; ok {
			r.update(u)
			t.applyAvatar(r.avatar, u)
		}
		return
	}
	if e.kind != entryChannel {
		r := t.userRows[e.id]
		// A user row is indented like its channel's row; the chevron's
		// invisible twin in it does the rest.
		r.setDepth(e.depth - 1)
		if u, ok := t.model.users[e.id]; ok {
			r.update(u, t.model.speaking[e.id])
			t.applyAvatar(r.avatar, u)
		}
		return
	}
	r := t.channelRows[e.id]
	r.setDepth(e.depth)
	r.setCurrent(e.id == t.model.selfChannel() && t.model.hasSelf())
	r.update(t.model.channels[e.id], t.model.isOpen(e.id))
	t.showOverview(e.id, r)
}

// UseSettings shows who is in a channel as the channel-users setting asks
// and the tree lines as tree-lines does,
// also when it changes, until ctx ends.
func (t *Tree) UseSettings(ctx context.Context, st settings.Settings) {
	t.setOverview(overviewModeOf(st.ChannelUsers()))
	t.setLines(st.TreeLines())
	stop := st.ConnectChanged(func(key string) {
		switch key {
		case "channel-users":
			t.setOverview(overviewModeOf(st.ChannelUsers()))
		case "tree-lines":
			t.setLines(st.TreeLines())
		}
	})
	context.AfterFunc(ctx, func() {
		glib.IdleAdd(func() bool {
			stop()
			return false
		})
	})
}

// setOverview shows who is in a channel as mode asks.
func (t *Tree) setOverview(mode overviewMode) {
	if t.overview == mode {
		return
	}
	t.overview = mode
	for id, r := range t.channelRows {
		t.showOverview(id, r)
	}
}

// showOverview shows on channel id's row who is in the channel.
func (t *Tree) showOverview(id uint32, r *channelRowWidgets) {
	direct, sub := overviewLimits(t.overviewWidth)
	r.showOverview(t.overview, t.model.overview(id, t.overview), direct, sub, t.model.self,
		func(s uint32) (bus.UserInfo, bool) { u, ok := t.model.users[s]; return u, ok }, t.applyAvatar)
}

// onListWidth shows as many avatars on the channel rows as the list's new
// width has room for; the rows change after the layout that set it.
func (t *Tree) onListWidth() {
	width := int(t.root.HAdjustment().PageSize())
	d, s := overviewLimits(width)
	oldD, oldS := overviewLimits(t.overviewWidth)
	t.overviewWidth = width
	if d == oldD && s == oldS {
		return
	}
	glib.IdleAdd(func() bool {
		for id, r := range t.channelRows {
			t.showOverview(id, r)
		}
		return false
	})
}

// inOrder marks the longest run of positions that is in increasing order
// (the rows that can stay where they are).
func inOrder(pos []int) []bool {
	// tails[k] is the index in pos ending the best run of length k+1.
	tails := []int{}
	prev := make([]int, len(pos))
	for i, p := range pos {
		k := sort.Search(len(tails), func(j int) bool { return pos[tails[j]] >= p })
		if k > 0 {
			prev[i] = tails[k-1]
		} else {
			prev[i] = -1
		}
		if k == len(tails) {
			tails = append(tails, i)
		} else {
			tails[k] = i
		}
	}
	out := make([]bool, len(pos))
	if len(tails) > 0 {
		for i := tails[len(tails)-1]; i >= 0; i = prev[i] {
			out[i] = true
		}
	}
	return out
}

// newRowFor builds the row for one walk entry and registers it.
func (t *Tree) newRowFor(e entry) gtk.Widgetter {
	switch e.kind {
	case entryChannel:
		id := e.id
		r := newChannelRow(t.model, id,
			func() { t.toggleExpand(id) },
			func(x, y float64) { t.showChannelMenu(id, x, y) },
			func() {
				// The row may outlive the channel until the pending rebuild.
				// While a user is being moved, a click only picks the target.
				if _, ok := t.model.channels[id]; ok && t.moving == nil {
					t.markTarget(rowID{id: id})
					t.b.Emit(bus.ChatTargetChanged{ChannelID: id})
				}
			})
		t.channelRows[id] = r
		onFocusEnter(r.root, func() {
			if r, ok := t.channelRows[id]; ok {
				r.focused = true
				r.publishExpanded()
			}
		})
		onFocusLeave(r.root, func() {
			if r, ok := t.channelRows[id]; ok {
				r.focused = false
				r.publishExpanded()
				r.announce()
			}
		})
		t.acceptDrops(r.root, func() (uint32, bool) { return id, true }, id)
		t.showOverview(id, r)
		return r.root
	case entryListener:
		key := listenerKey{e.id, e.channel}
		id := e.rowID()
		r := newListenerRow(t.model, key,
			func(x, y float64) { t.showListenerMenu(key, x, y) },
			func() {
				// The row may outlive the user until the pending rebuild.
				if _, ok := t.model.users[key.session]; ok {
					t.markTarget(id)
					t.b.Emit(bus.ChatTargetChanged{Session: key.session})
				}
			})
		t.listenerRows[key] = r
		r.setVolume(t.listenVolumeOf(key.channel))
		t.applyAvatar(r.avatar, t.model.users[key.session])
		t.acceptDrops(r.root, func() (uint32, bool) { return key.channel, true }, noExpand)
		return r.root
	default:
		session := e.id
		r := newUserRow(t.model, session,
			func(x, y float64) { t.showUserMenu(session, x, y) },
			func() {
				// The row may outlive the user until the pending rebuild.
				if _, ok := t.model.users[session]; ok && t.moving == nil {
					t.markTarget(rowID{user: true, id: session})
					t.b.Emit(bus.ChatTargetChanged{Session: session})
				}
			})
		t.userRows[session] = r
		onFocusLeave(r.root, func() {
			if r, ok := t.userRows[session]; ok {
				r.announce()
			}
		})
		t.applyAvatar(r.avatar, t.model.users[session])
		r.setLocalAudio(t.localAudioOf(session))
		t.dragUser(r, session)
		t.acceptDrops(r.root, func() (uint32, bool) {
			u, ok := t.model.users[session]
			return u.Channel, ok
		}, noExpand)
		return r.root
	}
}

// updateInPlace refreshes a single row without changing list structure.
func (t *Tree) updateInPlace(ev bus.Event) {
	switch e := ev.(type) {
	case bus.VoiceActivity:
		if r, ok := t.userRows[e.Session]; ok {
			if u, ok2 := t.model.users[e.Session]; ok2 {
				r.update(u, e.Active)
			}
		}
	case bus.UserUpdated:
		if r, ok := t.userRows[e.User.Session]; ok {
			r.update(e.User, t.model.speaking[e.User.Session])
			t.applyAvatar(r.avatar, e.User)
		}
		for k, r := range t.listenerRows {
			if k.session == e.User.Session {
				r.update(e.User)
				t.applyAvatar(r.avatar, e.User)
			}
		}
		for id, r := range t.channelRows {
			if r.stack.shows(e.User.Session) {
				t.showOverview(id, r)
			}
		}
	case bus.ChannelUpdated:
		if r, ok := t.channelRows[e.Channel.ID]; ok {
			if n, ok2 := t.model.channels[e.Channel.ID]; ok2 {
				r.update(n, t.model.isOpen(e.Channel.ID))
				t.showOverview(e.Channel.ID, r)
			}
		}
		// The channels below may be closed with it.
		t.refreshNoEntry()
		// Permission answers arrive as channel updates.
		t.refreshDragHandles()
		t.refreshDropHover()
	}
}

func (t *Tree) toggleExpand(id uint32) {
	if _, ok := t.model.channels[id]; ok {
		t.setExpanded(id, !t.model.isOpen(id))
	}
}

// setExpanded opens or closes a channel by adding or removing the rows
// below it; every other row stays as it is (focus, chat target mark,
// place on screen). While the rows do not match the model (a rebuild pending or
// held back by a menu, a drag or a pressed handle), the rebuild shows it.
func (t *Tree) setExpanded(id uint32, expanded bool) {
	n, ok := t.model.channels[id]
	if !ok || t.model.isOpen(id) == expanded {
		return
	}
	if t.rebuildPending || t.menu != nil || t.drag != nil || t.handlePressed {
		t.model.setOpen(id, expanded)
		t.scheduleRebuild()
		return
	}
	if expanded {
		t.model.setOpen(id, true)
		if r, ok := t.channelRows[id]; ok {
			r.update(n, true)
			t.showOverview(id, r)
		}
		t.insertMissingRows()
	} else {
		t.removeRowsBelow(id)
		t.model.setOpen(id, false)
		if r, ok := t.channelRows[id]; ok {
			r.update(n, false)
			t.showOverview(id, r)
		}
	}
	t.refreshDragHandles()
	t.refreshLines()
	t.refreshSelfBelow()
	t.refreshNoEntry()
	t.applyUnread()
	if t.moving != nil {
		t.refreshMoveMarks()
	}
}

// refreshSelfBelow marks the closed channel one's own channel is hidden
// in, and no other row.
func (t *Tree) refreshSelfBelow() {
	below, ok := t.model.selfBelow()
	for id, r := range t.channelRows {
		r.setSelfBelow(ok && id == below)
	}
}

// refreshNoEntry marks the channels one may not enter.
func (t *Tree) refreshNoEntry() {
	for id, r := range t.channelRows {
		r.setNoEntry(t.model.noEntry(id))
	}
}

// removeRowsBelow removes the rows shown inside channel id (its users and
// sub-channels, as far as they are open). The focus, if it was on one of
// them, goes to the channel's row.
func (t *Tree) removeRowsBelow(id uint32) {
	var focused rowID
	hasFocus := false
	if root := t.list.Root(); root != nil {
		if row := focusedRow(root.Focus(), t.list); row != nil {
			focused, hasFocus = t.rowIDOf(row)
		}
	}
	lost := false
	for _, e := range t.model.below(id) {
		if e.kind == entryChannel {
			if _, ok := t.channelRows[e.id]; ok {
				t.takeOut(e.rowID())
			}
		} else if e.kind == entryListener {
			if _, ok := t.listenerRows[listenerKey{e.id, e.channel}]; ok {
				t.takeOut(e.rowID())
			}
		} else if _, ok := t.userRows[e.id]; ok {
			t.takeOut(e.rowID())
		}
		lost = lost || (hasFocus && focused == e.rowID())
	}
	if r, ok := t.channelRows[id]; ok && lost {
		r.root.GrabFocus()
	}
}

// showChannelMenu opens a channel's menu at a point of its row (a right
// click or long press).
func (t *Tree) showChannelMenu(id uint32, x, y float64) {
	t.channelMenu(id, gdk.NewRectangle(int(x), int(y), 1, 1), false)
}

// channelMenu opens a channel's menu pointing at the area at of its row.
func (t *Tree) channelMenu(id uint32, at gdk.Rectangle, keyboard bool) {
	t.flushRebuild()
	r, ok := t.channelRows[id]
	if _, known := t.model.channels[id]; !ok || !known {
		return
	}
	name := ""
	if n, ok2 := t.model.channels[id]; ok2 {
		name = n.info.Name
	}
	channel := t.model.channelRef(id)
	a := ChannelMenuActions{
		Join: func(uint32) {
			t.b.Emit(bus.ChannelJoinRequested{ChannelRef: channel})
		},
		Listen: func(uint32) {
			t.b.Emit(bus.ListeningStartRequested{ChannelRef: channel})
		},
		StopListening: func(uint32) {
			t.b.Emit(bus.ListeningStopRequested{Channels: []bus.ChannelRef{channel}})
		},
		CreateSub: func(uint32) {
			admin.ShowCreateSub(t.parent, t.b, channel)
		},
		Edit: func(chID uint32) {
			if n, ok := t.model.channels[chID]; ok && n.info.Ref() == channel {
				admin.ShowChannelEditor(t.parent, t.b, n.info, admin.PageGeneral)
			}
		},
		Delete: func(uint32) {
			admin.ShowDelete(t.parent, t.b, channel, name)
		},
	}
	menu, refresh := buildChannelMenu(t.model, id, a)
	t.openMenu(&openMenu{popover: menu, row: rowID{id: id}, keyboard: keyboard}, refresh, permissionChannels(t.model, id, 0))
	rowmenu.PopupAt(r.root, menu, at)
}

// showUserMenu opens a user's menu at a point of their row (a right click
// or long press).
func (t *Tree) showUserMenu(session uint32, x, y float64) {
	t.userMenu(session, gdk.NewRectangle(int(x), int(y), 1, 1), false)
}

// userMenu opens a user's menu pointing at the area at of their row.
func (t *Tree) userMenu(session uint32, at gdk.Rectangle, keyboard bool) {
	t.flushRebuild()
	r, ok := t.userRows[session]
	if _, known := t.model.users[session]; !ok || !known {
		return
	}
	t.openUserMenu(session, rowID{user: true, id: session}, r.root, at, keyboard)
}

// openUserMenu opens a user's menu pointing at the area at of row, the
// row id names.
func (t *Tree) openUserMenu(session uint32, id rowID, row *gtk.ListBoxRow, at gdk.Rectangle, keyboard bool) {
	u, hasUser := t.model.users[session]
	user := t.model.userRef(session)

	var isMuted, isDeafened bool
	if hasUser {
		isMuted = u.Muted
		isDeafened = u.Deafened
	}

	userName := ""
	if hasUser {
		userName = u.Name
	}

	a := UserMenuActions{
		IsMuted:    isMuted,
		IsDeafened: isDeafened,

		LocalAudio: t.localAudioOf(session),

		Message: func() { t.b.Emit(bus.ChatTargetChanged{Session: session}) },
		Move:    func() { t.b.Emit(bus.UserMoveRequested{UserRef: user}) },
		// After the menu closed and gave the focus back.
		MoveTo: func() {
			glib.IdleAdd(func() { t.startMove(user) })
		},
		Mute:       func() { t.b.Emit(bus.UserMuteRequested{UserRef: user, Muted: !isMuted}) },
		Unsuppress: func() { t.b.Emit(bus.UserUnsuppressRequested{UserRef: user}) },
		Deafen:     func() { t.b.Emit(bus.UserDeafenRequested{UserRef: user, Deafened: !isDeafened}) },
		Priority: func() {
			priority := true
			if hasUser {
				priority = !u.PrioritySpeaker
			}
			t.b.Emit(bus.UserPriorityRequested{UserRef: user, Priority: priority})
		},
		Kick:     func() { admin.ShowKick(t.parent, t.b, user, userName) },
		Ban:      func() { admin.ShowBan(t.parent, t.b, user, userName) },
		Register: func() { t.b.Emit(bus.UserRegisterRequested{UserRef: user}) },
		Stats:    func() { admin.ShowUserStats(t.parent, t.b, user, userName) },
	}
	if session != t.model.self {
		a.SetLocalAudio = func(la localAudio) {
			t.b.Emit(bus.UserLocalAudioRequested{UserRef: user, Volume: la.volume, Muted: la.muted})
		}
	}
	menu, refresh := buildUserMenu(t.model, session, a)
	t.openMenu(&openMenu{popover: menu, row: id, keyboard: keyboard}, refresh, permissionChannels(t.model, 0, session))
	rowmenu.PopupAt(row, menu, at)
}

func (t *Tree) showListenerMenu(key listenerKey, x, y float64) {
	t.listenerMenu(key, gdk.NewRectangle(int(x), int(y), 1, 1), false)
}

// listenerMenu opens the menu of a listener's row pointing at the area at
// of it: one's own offers to stop listening, another user's is that user's
// menu.
func (t *Tree) listenerMenu(key listenerKey, at gdk.Rectangle, keyboard bool) {
	t.flushRebuild()
	r, ok := t.listenerRows[key]
	if !ok || !t.model.isListening(key.session, key.channel) {
		return
	}
	id := listenerRowID(key.session, key.channel)
	if key.session != t.model.self {
		t.openUserMenu(key.session, id, r.root, at, keyboard)
		return
	}
	channel := t.model.channelRef(key.channel)
	menu := buildListenerMenu(t.listenVolumeOf(key.channel),
		func(v float64) { t.b.Emit(bus.ListeningVolumeRequested{ChannelRef: channel, Volume: v}) },
		func() { t.b.Emit(bus.ListeningStopRequested{Channels: []bus.ChannelRef{channel}}) })
	t.openMenu(&openMenu{popover: menu, row: id, keyboard: keyboard}, nil, nil)
	rowmenu.PopupAt(r.root, menu, at)
}

// onKey handles keys pressed while the focus is in the list, before the
// list itself (capture phase):
//
//   - The arrow keys, Page Up/Down, Home and End only move the cursor, as
//     Ctrl with them does: the chat target, and with it the conversation
//     shown, stays. Enter opens the conversation or joins the channel, a
//     click does as before. Space opens the conversation too, but on a
//     channel does nothing; Ctrl+Space does nothing.
//   - The Menu key and Shift+F10 open the context menu of the focused
//     row, pointing at the whole row.
//   - Right and Left open and close channels and move along the tree
//     (see sideways); in right-to-left layouts they swap.
//   - Escape ends the search, unless something is being dragged.
func (t *Tree) onKey(keyval, _ uint, state gdk.ModifierType) bool {
	mods := state & (gdk.ShiftMask | gdk.ControlMask | gdk.AltMask | gdk.SuperMask)
	if t.moving != nil {
		if handled, ok := t.moveKey(keyval, mods); ok {
			return handled
		}
	}
	switch {
	case keyval == gdk.KEY_Escape && mods == 0:
		if !t.search.row.Visible() || t.drag != nil || t.handlePressed {
			return false
		}
		t.CloseSearch()
		return true
	case rowmenu.IsMenuKey(keyval, state):
		return t.menuForFocused()
	case (keyval == gdk.KEY_Right || keyval == gdk.KEY_KP_Right) && mods == 0:
		return t.sideways(t.list.Direction() != gtk.TextDirRTL)
	case (keyval == gdk.KEY_Left || keyval == gdk.KEY_KP_Left) && mods == 0:
		return t.sideways(t.list.Direction() == gtk.TextDirRTL)
	case (keyval == gdk.KEY_space || keyval == gdk.KEY_KP_Space) && mods == gdk.ControlMask:
		// GTK would activate the row (join the channel): Ctrl+Space
		// does nothing here.
		return true
	case (keyval == gdk.KEY_space || keyval == gdk.KEY_KP_Space) && mods == 0:
		return t.space()
	case mods&^gdk.ShiftMask != 0:
		return false // Ctrl, Alt, Super: GTK's own meaning
	}
	step, count := gtk.MovementDisplayLines, 0
	switch keyval {
	case gdk.KEY_Up, gdk.KEY_KP_Up:
		count = -1
	case gdk.KEY_Down, gdk.KEY_KP_Down:
		count = 1
	case gdk.KEY_Page_Up, gdk.KEY_KP_Page_Up:
		step, count = gtk.MovementPages, -1
	case gdk.KEY_Page_Down, gdk.KEY_KP_Page_Down:
		step, count = gtk.MovementPages, 1
	case gdk.KEY_Home, gdk.KEY_KP_Home:
		step, count = gtk.MovementBufferEnds, -1
	case gdk.KEY_End, gdk.KEY_KP_End:
		step, count = gtk.MovementBufferEnds, 1
	default:
		return false
	}
	// extend false, modify true: move the cursor without selecting.
	coreglib.BaseObject(t.list).Emit("move-cursor", step, count, false, true)
	return true
}

// sideways handles Right and Left on the focused row, as tree views do
// (in = Right, or Left in right-to-left layouts):
//
//   - In opens a closed channel; on an open one it moves the cursor to the
//     first row inside.
//   - Out closes an open channel; on a closed (or empty) channel it moves
//     the cursor to the parent channel, on a user to their channel.
//
// Otherwise (in on an empty channel or a user, out on the top channel)
// nothing happens. The chat target, and with it the
// conversation, stays.
func (t *Tree) sideways(right bool) bool {
	root := t.list.Root()
	if root == nil {
		return false
	}
	row := focusedRow(root.Focus(), t.list)
	if row == nil {
		return false
	}
	id, ok := t.rowIDOf(row)
	if !ok {
		return false
	}
	if id.user {
		if !right {
			if ch, ok := t.channelRows[t.channelOf(id)]; ok {
				ch.root.GrabFocus()
			}
		}
		return true
	}
	n, ok := t.model.channels[id.id]
	if !ok {
		return true
	}
	hasContent := len(n.children) > 0 || len(n.users) > 0 || len(n.listeners) > 0
	switch {
	case right && hasContent && !t.model.isOpen(id.id):
		t.setExpanded(id.id, true)
	case right && hasContent:
		if next := nextRow(row, false); next != nil {
			gtk.BaseWidget(next).GrabFocus()
		}
	case !right && hasContent && t.model.isOpen(id.id):
		t.setExpanded(id.id, false)
	case !right && !isRoot(id.id):
		if parent, ok := t.channelRows[n.info.ParentID]; ok {
			parent.root.GrabFocus()
		}
	}
	return true
}

// menuForFocused opens the context menu of the row that has the focus.
func (t *Tree) menuForFocused() bool {
	root := t.list.Root()
	if root == nil {
		return false
	}
	row := focusedRow(root.Focus(), t.list)
	if row == nil {
		return false
	}
	id, ok := t.rowIDOf(row)
	if !ok {
		return false
	}
	at := gdk.NewRectangle(0, 0, row.Width(), row.Height())
	if id.listener {
		t.listenerMenu(listenerKey{id.id, id.channel}, at, true)
	} else if id.user {
		t.userMenu(id.id, at, true)
	} else {
		t.channelMenu(id.id, at, true)
	}
	return true
}

// openMenu tracks the shown context menu so permission answers arriving
// while it is open update its entries, and asks the server for the
// permissions it still lacks. Rebuilds wait while it is open.
func (t *Tree) openMenu(m *openMenu, refresh func(), channels []uint32) {
	t.cancelMove(false)
	t.menuRefresh = refresh
	t.menu = m
	m.popover.ConnectClosed(func() {
		if t.menu != m {
			return
		}
		t.menu, t.menuRefresh = nil, nil
		t.flushRebuild()
		if m.keyboard {
			t.focusAfterMenu(m.row)
		}
	})
	for _, id := range channels {
		if _, known := t.model.channelPerm(id); !known {
			t.b.Emit(bus.ChannelPermissionRequested{ChannelRef: t.model.channelRef(id)})
		}
	}
}

// focusAfterMenu gives the focus back to the row of a menu opened with the
// keyboard, once the chosen entry has run: unless that entry moved the
// focus elsewhere (a dialog, the message composer). The row may have been
// replaced by the rebuild that waited for the menu.
func (t *Tree) focusAfterMenu(id rowID) {
	glib.IdleAdd(func() {
		root := t.list.Root()
		if root == nil || t.moving != nil {
			return
		}
		if f := root.Focus(); f != nil && focusedRow(f, t.list) == nil {
			return
		}
		if row := t.rowFor(id); row != nil {
			row.GrabFocus()
		}
	})
}

// sameRow reports whether a and b wrap the same GtkListBoxRow. Signal
// callbacks hand over a fresh Go wrapper for the row, so comparing the Go
// pointers never matches; the underlying GObject pointer does.
func sameRow(a, b *gtk.ListBoxRow) bool {
	if a == nil || b == nil {
		return false
	}
	return coreglib.BaseObject(a).Native() == coreglib.BaseObject(b).Native()
}

// onActivate fires when the user double-clicks or presses Enter on a row
// (or Space on a user, see space). The row becomes the chat target; channel rows also
// request a join, user rows open the conversation, also when the row is
// the chat target already. The row may still show a channel or user that
// a pending rebuild removes: only those the model knows count.
func (t *Tree) onActivate(row *gtk.ListBoxRow) {
	if t.moving != nil {
		// A double-click while a user is being moved: on a channel it is
		// Enter there, on a user nothing.
		for id, r := range t.channelRows {
			if sameRow(r.root, row) {
				t.commitMove(id)
			}
		}
		return
	}
	for id, r := range t.channelRows {
		if sameRow(r.root, row) {
			if _, ok := t.model.channels[id]; ok {
				t.markTarget(rowID{id: id})
				t.b.Emit(bus.ChatTargetChanged{ChannelID: id})
				t.b.Emit(bus.ChannelJoinRequested{ChannelRef: t.model.channelRef(id)})
				if t.model.searching() && t.model.hasSelf() && id == t.model.selfChannel() {
					// Nothing will change on the server: the search ends here.
					t.model.openTo(id)
					row.GrabFocus()
					t.CloseSearch()
				}
			}
			return
		}
	}
	for session, r := range t.userRows {
		if sameRow(r.root, row) {
			if _, ok := t.model.users[session]; ok {
				t.markTarget(rowID{user: true, id: session})
				t.b.Emit(bus.ChatTargetChanged{Session: session})
			}
			return
		}
	}
	for k, r := range t.listenerRows {
		if sameRow(r.root, row) {
			if _, ok := t.model.users[k.session]; ok {
				t.markTarget(listenerRowID(k.session, k.channel))
				t.b.Emit(bus.ChatTargetChanged{Session: k.session})
			}
			return
		}
	}
}

// space handles Space on the focused row: on a user it opens the
// conversation, as Enter does; joining a channel takes Enter or a
// double-click.
func (t *Tree) space() bool {
	root := t.list.Root()
	if root == nil {
		return false
	}
	row := focusedRow(root.Focus(), t.list)
	if row == nil {
		return false
	}
	if id, ok := t.rowIDOf(row); ok && id.user {
		t.onActivate(row)
	}
	return true
}

// markTarget marks id's row as the chat target, as a selected row looks
// and as assistive technologies know a selected row, and unmarks the row
// marked before.
func (t *Tree) markTarget(id rowID) {
	if t.hasTarget && t.target != id {
		if row := t.rowFor(t.target); row != nil {
			showTarget(row, false)
		}
	}
	t.target, t.hasTarget = id, true
	if row := t.rowFor(id); row != nil {
		showTarget(row, true)
	}
}

// showTarget shows row as the chat target or as an ordinary row.
func showTarget(row *gtk.ListBoxRow, on bool) {
	if !on {
		row.UnsetStateFlags(gtk.StateFlagSelected)
		row.ResetState(gtk.AccessibleStateSelected)
		return
	}
	row.SetStateFlags(gtk.StateFlagSelected, false)
	// A "boolean or undefined" state: GTK reads it as an int (see
	// setExpandedState).
	row.UpdateState([]gtk.AccessibleState{gtk.AccessibleStateSelected},
		[]coreglib.Value{*coreglib.NewValue(int32(1))})
}
