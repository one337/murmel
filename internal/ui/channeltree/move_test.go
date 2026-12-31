package channeltree

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/ui/clicktest"
	"github.com/one337/murmel/internal/ui/rendertest"
)

// Channel and user ids of the move tree.
const (
	mvRoot, mvLobby, mvGames, mvStrategy, mvShooter, mvMusic, mvQuiet = 0, 1, 2, 3, 4, 5, 6
	mvSelf, mvAnna, mvBen, mvCara, mvDora                             = 1, 2, 3, 4, 5
)

// moveTree shows
//
//	Root
//	  Lobby: me, Anna, Ben
//	  Games
//	    Strategy
//	    Shooter (full: room for one, Dora; no Write there)
//	  Music: Cara (closed)
//	  Quiet (permissions not known yet)
//
// with Move, Enter and Write everywhere else, in a window with an entry
// and a label below the tree; the focus is on Anna's row.
func moveTree(t *testing.T) (*Tree, *bus.Bus, *gtk.Entry, keys) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b := bus.New(nil)
	var tree *Tree
	var win *gtk.Window
	var entry *gtk.Entry
	onMain(func() {
		win = gtk.NewWindow()
		win.SetDefaultSize(320, 600)
		tree = NewTree(ctx, b, win)
		entry = gtk.NewEntry()
		box := gtk.NewBox(gtk.OrientationVertical, 0)
		box.Append(tree.Root())
		box.Append(entry)
		box.Append(gtk.NewLabel("beside"))
		win.SetChild(box)
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	all := p(gumble.PermissionMove, gumble.PermissionEnter, gumble.PermissionWrite)
	noWrite := p(gumble.PermissionMove, gumble.PermissionEnter)
	ev := bus.Connected{SelfSession: mvSelf}
	ev.Channels = []bus.ChannelInfo{
		{ID: mvRoot, Name: "Root", Permissions: all},
		{ID: mvLobby, ParentID: mvRoot, Name: "Lobby", Permissions: all},
		{ID: mvGames, ParentID: mvRoot, Name: "Games", Permissions: all},
		{ID: mvStrategy, ParentID: mvGames, Name: "Strategy", Permissions: all},
		{ID: mvShooter, ParentID: mvGames, Name: "Shooter", Permissions: noWrite, MaxUsers: 1},
		{ID: mvMusic, ParentID: mvRoot, Name: "Music", Permissions: all},
		{ID: mvQuiet, ParentID: mvRoot, Name: "Quiet"},
	}
	ev.Users = []bus.UserInfo{
		{Session: mvSelf, Name: "me", Channel: mvLobby},
		{Session: mvAnna, Name: "Anna", Channel: mvLobby},
		{Session: mvBen, Name: "Ben", Channel: mvLobby},
		{Session: mvCara, Name: "Cara", Channel: mvMusic},
		{Session: mvDora, Name: "Dora", Channel: mvShooter},
	}
	b.Emit(ev)
	waitFor(t, "the tree to be built", func() bool { return len(tree.channelRows) == 7 && len(tree.userRows) == 5 })
	time.Sleep(3 * rebuildInterval)
	onMain(func() { tree.setExpanded(mvMusic, false) })
	focusRow(t, tree, rowID{user: true, id: mvAnna})
	return tree, b, entry, keys{tree}
}

// startMoving starts moving session as the user does: the Menu key on the
// focused row, then "Move…".
func startMoving(t *testing.T, tree *Tree, session uint32) {
	t.Helper()
	id := rowID{user: true, id: session}
	focusRow(t, tree, id)
	onMain(func() { tree.menuForFocused() })
	pop := shownMenu(t, tree, id)
	onMain(func() {
		if !pop.ActivateAction("ctx.move-to", nil) {
			t.Error("the user's menu has no Move… entry")
		}
		pop.Popdown()
	})
	waitFor(t, "the move to start", func() bool { return tree.moving != nil })
}

func channelFocus(t *testing.T, tree *Tree) uint32 {
	t.Helper()
	id, ok := focused(tree)
	if !ok || id.user || id.listener {
		t.Fatalf("the focus is on %+v (in the list %v), not on a channel", id, ok)
	}
	return id.id
}

func desc(tree *Tree, ch uint32) string {
	var d string
	onMain(func() { d = tree.channelRows[ch].text.desc })
	return d
}

// "Move…" starts choosing the channel: the focus goes to the user's
// channel, the user's row is marked, the bar names the user, the channels
// say what Enter would do there.
func TestGTKMoveStartsOnTheUsersChannel(t *testing.T) {
	needGTK(t)
	tree, _, _, _ := moveTree(t)
	startMoving(t, tree, mvAnna)
	if got := channelFocus(t, tree); got != mvLobby {
		t.Errorf("the focus is on channel %d, want Anna's channel Lobby", got)
	}
	onMain(func() {
		if !tree.moveBar.Widget().IsVisible() || tree.moveBar.Title() != "Move Anna" {
			t.Errorf("bar visible %v with %q, want it to name Anna", tree.moveBar.Widget().IsVisible(), tree.moveBar.Title())
		}
		if r := tree.userRows[mvAnna]; !r.root.HasCSSClass("moving-user") || !r.moveBadge.IsVisible() {
			t.Error("Anna's row is not marked as being moved")
		}
		if r := tree.userRows[mvBen]; r.root.HasCSSClass("moving-user") || r.moveBadge.IsVisible() {
			t.Error("Ben's row is marked as being moved")
		}
		sh := tree.channelRows[mvShooter]
		if !sh.root.HasCSSClass("move-blocked") || !sh.blocked.IsVisible() {
			t.Error("the full Shooter channel is not marked as locked")
		}
		if !tree.channelRows[mvStrategy].root.HasCSSClass("move-yes") || !tree.channelRows[mvQuiet].root.HasCSSClass("move-maybe") {
			t.Error("Strategy and Quiet are not marked as targets")
		}
		if tree.channelRows[mvStrategy].root.HasTooltip() {
			t.Error("the rows still offer “Double-click to join”")
		}
	})
	for ch, want := range map[uint32]string{
		mvStrategy: "target", mvQuiet: "target, the server decides", mvShooter: "locked",
	} {
		if d := desc(tree, ch); !strings.HasPrefix(d, want) {
			t.Errorf("channel %d says %q, want it to begin with %q", ch, d, want)
		}
	}
}

// The menu entry is there only where the user can be moved at all.
func TestGTKMoveEntryNeedsMove(t *testing.T) {
	needGTK(t)
	tree, b, _, _ := moveTree(t)
	enter := p(gumble.PermissionEnter)
	b.Emit(bus.ChannelUpdated{Channel: bus.ChannelInfo{ID: mvMusic, ParentID: mvRoot, Name: "Music", Permissions: enter}})
	time.Sleep(2 * rebuildInterval)
	onMain(func() { tree.setExpanded(mvMusic, true) })
	waitFor(t, "Cara's row", func() bool { _, ok := tree.userRows[mvCara]; return ok })
	id := rowID{user: true, id: mvCara}
	focusRow(t, tree, id)
	onMain(func() { tree.menuForFocused() })
	pop := shownMenu(t, tree, id)
	onMain(func() {
		pop.ActivateAction("ctx.move-to", nil)
		pop.Popdown()
	})
	time.Sleep(3 * rebuildInterval)
	onMain(func() {
		if tree.moving != nil {
			t.Error("moving Cara started without Move in her channel")
		}
	})
}

// Up and Down step over the channels only, locked ones included; Home and
// End go to the first and last channel. The list sorts channels by name:
// Root, Games, Shooter (Dora), Strategy, Lobby (me, Anna, Ben), Music,
// Quiet.
func TestGTKMoveArrowsStepOverChannels(t *testing.T) {
	needGTK(t)
	tree, _, _, keys := moveTree(t)
	startMoving(t, tree, mvAnna)
	for _, step := range []struct {
		key  uint
		want uint32
	}{
		{gdk.KEY_Down, mvMusic}, {gdk.KEY_Down, mvQuiet}, {gdk.KEY_Down, mvQuiet},
		{gdk.KEY_Up, mvMusic}, {gdk.KEY_Up, mvLobby}, {gdk.KEY_Up, mvStrategy}, {gdk.KEY_Up, mvShooter},
		{gdk.KEY_KP_Up, mvGames}, {gdk.KEY_Home, mvRoot}, {gdk.KEY_End, mvQuiet},
	} {
		var handled bool
		onMain(func() { handled = press(keys, step.key, 0) })
		if got := channelFocus(t, tree); !handled || got != step.want {
			t.Fatalf("key %d: handled %v, focus on %d, want channel %d", step.key, handled, got, step.want)
		}
	}
}

// Right opens a closed channel and on an open one goes to its first
// sub-channel, over its users; Left closes as usual.
func TestGTKMoveRightOpensAndEnters(t *testing.T) {
	needGTK(t)
	tree, _, _, keys := moveTree(t)
	startMoving(t, tree, mvAnna)
	onMain(func() { tree.channelRows[mvMusic].root.GrabFocus() })
	onMain(func() { press(keys, gdk.KEY_Right, 0) })
	waitFor(t, "Music to open", func() bool { return tree.model.channels[mvMusic].expanded })
	onMain(func() { press(keys, gdk.KEY_Right, 0) })
	if got := channelFocus(t, tree); got != mvMusic {
		t.Errorf("Right on open Music without sub-channels moved the focus to %d", got)
	}
	onMain(func() { tree.channelRows[mvRoot].root.GrabFocus() })
	onMain(func() { press(keys, gdk.KEY_Right, 0) })
	if got := channelFocus(t, tree); got != mvGames {
		t.Errorf("Right on the open root went to %d, want its first sub-channel Games", got)
	}
	onMain(func() { press(keys, gdk.KEY_Right, 0) })
	if got := channelFocus(t, tree); got != mvShooter {
		t.Errorf("Right on Games went to %d, want its first sub-channel Shooter", got)
	}
	onMain(func() { tree.channelRows[mvLobby].root.GrabFocus() })
	onMain(func() { press(keys, gdk.KEY_Right, 0) })
	if got := channelFocus(t, tree); got != mvLobby {
		t.Errorf("Right on Lobby (users only) went to %d, want it to stay", got)
	}
	onMain(func() { press(keys, gdk.KEY_Left, 0) })
	waitFor(t, "Lobby to close", func() bool { return !tree.model.channels[mvLobby].expanded })
	if tree.moving == nil {
		t.Error("closing the moved user's channel ended the move")
	}
}

// Enter on a locked channel does nothing; on the user's own channel it
// ends without moving, the focus back on the user.
func TestGTKMoveEnterOnLockedAndCurrent(t *testing.T) {
	needGTK(t)
	tree, b, _, keys := moveTree(t)
	moves := record[bus.UserMoveRequested](t, b)
	startMoving(t, tree, mvAnna)
	onMain(func() { tree.channelRows[mvShooter].root.GrabFocus() })
	onMain(func() { press(keys, gdk.KEY_Return, 0) })
	if tree.moving == nil {
		t.Fatal("Enter on the locked channel ended the move")
	}
	onMain(func() { tree.channelRows[mvLobby].root.GrabFocus() })
	onMain(func() { press(keys, gdk.KEY_KP_Enter, 0) })
	onMain(func() {
		if tree.moving != nil || tree.moveBar.Widget().IsVisible() {
			t.Error("Enter on Anna's own channel did not end the move")
		}
	})
	if got, _ := focused(tree); got != (rowID{user: true, id: mvAnna}) {
		t.Errorf("the focus is on %+v, want Anna's row", got)
	}
	if got := moves(0); len(got) != 0 {
		t.Errorf("moves sent: %+v", got)
	}
	onMain(func() {
		for id, r := range tree.channelRows {
			if r.move != moveNone || r.root.HasCSSClass("move-blocked") || r.blocked.IsVisible() {
				t.Errorf("channel %d keeps its mark after the move ended", id)
			}
		}
		if tree.userRows[mvAnna].root.HasCSSClass("moving-user") {
			t.Error("Anna's row keeps its mark")
		}
		if !tree.channelRows[mvStrategy].root.HasTooltip() {
			t.Error("the rows lost their tooltips after the move")
		}
	})
	if d := desc(tree, mvShooter); strings.Contains(d, "locked") {
		t.Errorf("Shooter still says %q", d)
	}
}

// Enter on a target moves the user there; once the server reports it the
// focus is on the user's row in the new channel.
func TestGTKMoveEnterMovesAndFollows(t *testing.T) {
	needGTK(t)
	tree, b, _, keys := moveTree(t)
	moves := record[bus.UserMoveRequested](t, b)
	startMoving(t, tree, mvAnna)
	onMain(func() { tree.channelRows[mvStrategy].root.GrabFocus() })
	onMain(func() { press(keys, gdk.KEY_Return, 0) })
	got := moves(1)
	if len(got) != 1 || got[0].Session != mvAnna || got[0].ChannelID != mvStrategy || !got[0].ToChannel {
		t.Fatalf("moves sent %+v, want Anna to Strategy", got)
	}
	onMain(func() {
		if tree.moving != nil || tree.moveBar.Widget().IsVisible() {
			t.Error("the move mode is still on after Enter")
		}
	})
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: mvAnna, Name: "Anna", Channel: mvStrategy}})
	waitFor(t, "the focus on Anna in Strategy", func() bool {
		root := tree.list.Root()
		row := focusedRow(root.Focus(), tree.list)
		id, ok := rowID{}, false
		if row != nil {
			id, ok = tree.rowIDOf(row)
		}
		return ok && id == rowID{user: true, id: mvAnna} && tree.model.users[mvAnna].Channel == mvStrategy
	})
}

// A double-click on a channel moves too; on a user it does nothing.
func TestGTKMoveDoubleClick(t *testing.T) {
	needGTK(t)
	tree, b, _, _ := moveTree(t)
	moves := record[bus.UserMoveRequested](t, b)
	targets := record[bus.ChatTargetChanged](t, b)
	startMoving(t, tree, mvAnna)
	onMain(func() { tree.userRows[mvBen].root.Emit("activate") })
	if tree.moving == nil {
		t.Fatal("activating Ben's row ended the move")
	}
	onMain(func() { tree.channelRows[mvQuiet].root.Emit("activate") })
	if got := moves(1); len(got) != 1 || got[0].ChannelID != mvQuiet {
		t.Errorf("moves sent %+v, want Anna to Quiet", got)
	}
	if got := targets(0); len(got) != 0 {
		t.Errorf("the chat target changed: %+v", got)
	}
}

// Moving oneself joins the channel, as a double click on it does.
func TestGTKMoveSelfJoins(t *testing.T) {
	needGTK(t)
	tree, b, _, keys := moveTree(t)
	joins := record[bus.ChannelJoinRequested](t, b)
	moves := record[bus.UserMoveRequested](t, b)
	startMoving(t, tree, mvSelf)
	onMain(func() { tree.channelRows[mvStrategy].root.GrabFocus() })
	onMain(func() { press(keys, gdk.KEY_Return, 0) })
	if got := joins(1); len(got) != 1 || got[0].ChannelID != mvStrategy {
		t.Errorf("joins sent %+v, want Strategy", got)
	}
	if got := moves(0); len(got) != 0 {
		t.Errorf("moves sent %+v, want none", got)
	}
}

// Without an answer from the server the focus goes back to the user where
// they are after moveAnswerWait.
func TestGTKMoveWithoutAnswerFocusesTheUser(t *testing.T) {
	needGTK(t)
	tree, _, _, keys := moveTree(t)
	startMoving(t, tree, mvAnna)
	onMain(func() { tree.channelRows[mvStrategy].root.GrabFocus() })
	onMain(func() { press(keys, gdk.KEY_Return, 0) })
	time.Sleep(moveAnswerWait - time.Second)
	if got := channelFocus(t, tree); got != mvStrategy {
		t.Fatalf("the focus left Strategy for %d before the wait ended", got)
	}
	waitFor(t, "the focus on Anna in Lobby", func() bool {
		row := focusedRow(tree.list.Root().Focus(), tree.list)
		id, ok := rowID{}, false
		if row != nil {
			id, ok = tree.rowIDOf(row)
		}
		return ok && id == rowID{user: true, id: mvAnna}
	})
}

// The answer does not pull the focus out of the rest of the window.
func TestGTKMoveAnswerLeavesOtherFocus(t *testing.T) {
	needGTK(t)
	tree, b, entry, keys := moveTree(t)
	startMoving(t, tree, mvAnna)
	onMain(func() { tree.channelRows[mvStrategy].root.GrabFocus() })
	onMain(func() { press(keys, gdk.KEY_Return, 0) })
	onMain(func() { entry.GrabFocus() })
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: mvAnna, Name: "Anna", Channel: mvStrategy}})
	time.Sleep(3 * rebuildInterval)
	onMain(func() {
		if f := tree.list.Root().Focus(); f == nil || !gtk.BaseWidget(f).IsAncestor(entry) {
			t.Error("the move took the focus from the entry")
		}
	})
}

// Escape, the bar's Cancel button and the focus going elsewhere cancel
// without moving; Escape and Cancel give the focus back to the user.
func TestGTKMoveCancels(t *testing.T) {
	needGTK(t)
	tree, _, entry, keys := moveTree(t)
	b := tree.b
	moves := record[bus.UserMoveRequested](t, b)
	anna := rowID{user: true, id: mvAnna}

	startMoving(t, tree, mvAnna)
	onMain(func() { press(keys, gdk.KEY_Down, 0) })
	onMain(func() { press(keys, gdk.KEY_Escape, 0) })
	if got, _ := focused(tree); tree.moving != nil || got != anna {
		t.Errorf("Escape: moving %v, focus on %+v, want ended and on Anna", tree.moving != nil, got)
	}

	startMoving(t, tree, mvAnna)
	onMain(func() { barButton(t, tree, "Cancel").Emit("clicked") })
	if got, _ := focused(tree); tree.moving != nil || got != anna {
		t.Errorf("Cancel: moving %v, focus on %+v, want ended and on Anna", tree.moving != nil, got)
	}

	startMoving(t, tree, mvAnna)
	onMain(func() { entry.GrabFocus() })
	waitFor(t, "the move to end", func() bool { return tree.moving == nil && !tree.moveBar.Widget().IsVisible() })
	if got := moves(0); len(got) != 0 {
		t.Errorf("moves sent: %+v", got)
	}
}

// A context menu cancels the move.
func TestGTKMoveMenuCancels(t *testing.T) {
	needGTK(t)
	tree, _, _, keys := moveTree(t)
	startMoving(t, tree, mvAnna)
	onMain(func() { press(keys, gdk.KEY_Menu, 0) })
	onMain(func() {
		if tree.moving != nil {
			t.Error("the context menu did not cancel the move")
		}
		if tree.menu != nil {
			tree.menu.popover.Popdown()
		}
	})
}

// The user leaving ends the move.
func TestGTKMoveUserLeaves(t *testing.T) {
	needGTK(t)
	tree, b, _, _ := moveTree(t)
	startMoving(t, tree, mvAnna)
	b.Emit(bus.UserRemoved{Session: mvAnna})
	waitFor(t, "the move to end", func() bool { return tree.moving == nil && !tree.moveBar.Widget().IsVisible() })
}

// Changes during the move keep it going: a new channel gets its mark, the
// focused channel going away leaves the focus on a channel, and Anna being
// moved by someone else makes her new channel the current one.
func TestGTKMoveFollowsChanges(t *testing.T) {
	needGTK(t)
	tree, b, _, _ := moveTree(t)
	startMoving(t, tree, mvAnna)
	all := p(gumble.PermissionMove, gumble.PermissionEnter, gumble.PermissionWrite)
	b.Emit(bus.ChannelAdded{Channel: bus.ChannelInfo{ID: 7, ParentID: mvGames, Name: "Puzzle", Permissions: all}})
	waitFor(t, "the new channel marked", func() bool {
		r, ok := tree.channelRows[7]
		return ok && r.move == moveYes
	})
	onMain(func() { tree.channelRows[7].root.GrabFocus() })
	b.Emit(bus.ChannelRemoved{ID: 7})
	waitFor(t, "the channel gone", func() bool { _, ok := tree.channelRows[7]; return !ok })
	time.Sleep(2 * rebuildInterval)
	channelFocus(t, tree)
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: mvAnna, Name: "Anna", Channel: mvStrategy}})
	waitFor(t, "Strategy as Anna's channel", func() bool {
		return tree.channelRows[mvStrategy].move == moveCurrent && tree.channelRows[mvLobby].move == moveYes
	})
	if tree.moving == nil {
		t.Error("the move ended")
	}
}

// Permissions that arrive during the move change the marks.
func TestGTKMovePermissionsArrive(t *testing.T) {
	needGTK(t)
	tree, b, _, _ := moveTree(t)
	startMoving(t, tree, mvAnna)
	b.Emit(bus.ChannelUpdated{Channel: bus.ChannelInfo{ID: mvQuiet, ParentID: mvRoot, Name: "Quiet",
		Permissions: p(gumble.PermissionMove, gumble.PermissionEnter)}})
	waitFor(t, "Quiet as a sure target", func() bool { return tree.channelRows[mvQuiet].move == moveYes })
}

// A click on a channel picks it as the target and moves nobody yet; a click
// outside the tree cancels the move, also where nothing takes the focus.
func TestGTKMoveClicks(t *testing.T) {
	needGTK(t)
	tree, b, entry, _ := moveTree(t)
	moves := record[bus.UserMoveRequested](t, b)
	startMoving(t, tree, mvAnna)
	for _, id := range []uint32{mvStrategy, mvShooter, mvGames} {
		clickOn(t, tree.channelRows[id].root)
		waitFor(t, "the target to be picked", func() bool {
			row := tree.focusInTree()
			return row != nil && sameRow(row, tree.channelRows[id].root)
		})
	}
	time.Sleep(rebuildInterval)
	onMain(func() {
		if tree.moving == nil {
			t.Error("a click on a channel ended the move")
		}
	})
	if got := moves(0); len(got) != 0 {
		t.Errorf("clicks moved %+v", got)
	}
	clickOn(t, entry.NextSibling())
	waitFor(t, "the move to end", func() bool { return tree.moving == nil })
}

// clickOn clicks w for real, once it stands still: rows that were added or
// moved have their place only with the next frame, which can take a while.
func clickOn(t *testing.T, w gtk.Widgetter) {
	t.Helper()
	var x, y int
	frames := 0
	onMain(func() {
		// The first frame may be past its layout already.
		gtk.BaseWidget(w).AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
			frames++
			return frames < 3
		})
	})
	waitFor(t, "the widget to stand still", func() (ok bool) {
		nx, ny, ok := clicktest.Center(w)
		ok = ok && frames >= 3 && nx == x && ny == y
		x, y = nx, ny
		return ok
	})
	if err := clicktest.Click(x, y); err != nil {
		t.Fatal(err)
	}
}

// barButton is the bar's button with this label or tooltip. Main loop only.
func barButton(t *testing.T, tree *Tree, name string) (found *gtk.Button) {
	t.Helper()
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		if b, ok := w.(*gtk.Button); ok && (b.Label() == name || b.TooltipText() == name) {
			found = b
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(c)
		}
	}
	walk(tree.moveBar.Widget())
	if found == nil {
		t.Errorf("the bar has no button %q", name)
		found = gtk.NewButton()
	}
	return found
}

// theButton is barButton for use outside the main loop.
func theButton(t *testing.T, tree *Tree, name string) (b *gtk.Button) {
	t.Helper()
	onMain(func() { b = barButton(t, tree, name) })
	return b
}

// barState is the target and whether the arrows and Done can be pressed.
type barState struct {
	target         uint32
	up, down, done bool
}

// barShows is the bar's state; the target must be the only row marked so.
func barShows(t *testing.T, tree *Tree) (s barState) {
	t.Helper()
	onMain(func() {
		if tree.moving == nil {
			t.Error("nobody is being moved")
			return
		}
		s = barState{tree.moving.target, barButton(t, tree, "Previous channel").IsSensitive(),
			barButton(t, tree, "Next channel").IsSensitive(), barButton(t, tree, "Done").IsSensitive()}
		for id, r := range tree.channelRows {
			if got := r.root.HasCSSClass("move-target"); got != (id == s.target) {
				t.Errorf("channel %d marked as the target: %v, the target is %d", id, got, s.target)
			}
		}
	})
	return s
}

// Clicks on the bar's arrows go from channel to channel as the arrow keys
// do, also onto a locked one, where Done is off; at the ends of the list
// the arrow is off. Done moves the user there.
func TestGTKMoveWithTheBar(t *testing.T) {
	needGTK(t)
	tree, b, _, keys := moveTree(t)
	moves := record[bus.UserMoveRequested](t, b)
	startMoving(t, tree, mvAnna)
	if got := barShows(t, tree); got != (barState{mvLobby, true, true, true}) {
		t.Errorf("at first %+v", got)
	}
	for _, step := range []struct {
		button string
		want   barState
	}{
		{"Previous channel", barState{mvStrategy, true, true, true}},
		{"Previous channel", barState{mvShooter, true, true, false}},
		{"Previous channel", barState{mvGames, true, true, true}},
		{"Previous channel", barState{mvRoot, false, true, true}},
		{"Next channel", barState{mvGames, true, true, true}},
		{"Next channel", barState{mvShooter, true, true, false}},
	} {
		clickOn(t, theButton(t, tree, step.button))
		waitFor(t, "the target", func() bool { return tree.moving != nil && tree.moving.target == step.want.target })
		if got := barShows(t, tree); got != step.want {
			t.Errorf("%s: %+v, want %+v", step.button, got, step.want)
		}
		if got := channelFocus(t, tree); got != step.want.target {
			t.Errorf("%s: the focus is on %d, want %d", step.button, got, step.want.target)
		}
	}
	onMain(func() { press(keys, gdk.KEY_End, 0) })
	if got := barShows(t, tree); got != (barState{mvQuiet, true, false, true}) {
		t.Errorf("at the end %+v", got)
	}
	if got := moves(0); len(got) != 0 {
		t.Errorf("moved before Done: %+v", got)
	}
	onMain(func() { press(keys, gdk.KEY_Up, 0) })
	clickOn(t, theButton(t, tree, "Done"))
	if got := moves(1); len(got) != 1 || got[0].Session != mvAnna || got[0].ChannelID != mvMusic {
		t.Errorf("moves sent %+v, want Anna to Music", got)
	}
	onMain(func() {
		if tree.moving != nil || tree.moveBar.Widget().IsVisible() {
			t.Error("Done did not end the move")
		}
		for id, r := range tree.channelRows {
			if r.root.HasCSSClass("move-target") {
				t.Errorf("channel %d is still marked as the target", id)
			}
		}
	})
}

// The target picked with the pointer has a line around it, whatever it is
// for the user: their own channel, a sure target, a locked one, or one the
// server decides about. The others have none.
func TestGTKMoveTargetShows(t *testing.T) {
	needGTK(t)
	appStyle(t, "")
	tree, _, _, _ := moveTree(t)
	startMoving(t, tree, mvAnna)
	lined := func(ch uint32) bool {
		row := tree.channelRows[ch].root
		p, drawn := rendertest.Draw(row)
		at, ok := row.ComputeBounds(row) // with the padding, which the line is around
		if !drawn || !ok {
			return false
		}
		edge, ok := p.AtWidget(int(at.X()), int(at.Y()+at.Height()/2))
		return ok && edge[3] > 40
	}
	for _, step := range []struct {
		button string
		target uint32
	}{
		{"", mvLobby}, {"Previous channel", mvStrategy}, {"Previous channel", mvShooter}, {"Next channel", mvStrategy},
		{"Next channel", mvLobby}, {"Next channel", mvMusic}, {"Next channel", mvQuiet},
	} {
		if step.button != "" {
			clickOn(t, theButton(t, tree, step.button))
		}
		waitFor(t, "a line around the target alone", func() bool {
			if tree.moving == nil || tree.moving.target != step.target {
				return false
			}
			for id := range tree.channelRows {
				if id != mvRoot && lined(id) != (id == step.target) { // Root is selected
					return false
				}
			}
			return true
		})
	}
}

// With the keyboard on the bar's buttons: the target moves on while the
// focus stays on the arrow, until the arrow is off, and scrolls into view;
// Tab goes round; Enter on Done moves the user, and the focus is back in the
// list.
func TestGTKMoveBarWithTheKeyboard(t *testing.T) {
	needGTK(t)
	tree, b, _, _ := moveTree(t)
	moves := record[bus.UserMoveRequested](t, b)
	onMain(func() { // room for about two rows
		tree.root.SetVExpand(false)
		tree.root.SetMinContentHeight(90)
		tree.root.SetMaxContentHeight(90)
	})
	startMoving(t, tree, mvAnna)
	tab := func(key uint) {
		onMain(func() {
			if !tree.moveBarKey(key, 0) {
				t.Error("Tab leaves the move")
			}
		})
	}
	has := func(name string) (ok bool) {
		onMain(func() { ok = barButton(t, tree, name).HasFocus() })
		return ok
	}
	inView := func() {
		t.Helper()
		waitFor(t, "the target in view", func() bool {
			at, ok := tree.channelRows[tree.moving.target].root.ComputeBounds(tree.root)
			return ok && at.Height() > 0 && at.Y() >= -1 && int(at.Y()+at.Height()) <= tree.root.Height()+1
		})
	}
	for _, name := range []string{"Previous channel", "Next channel", "Cancel", "Done"} {
		if tab(gdk.KEY_Tab); !has(name) {
			t.Fatalf("Tab does not reach %s", name)
		}
	}
	if tab(gdk.KEY_Tab); channelFocus(t, tree) != mvLobby {
		t.Error("Tab does not go back to the target")
	}
	for range 3 {
		tab(gdk.KEY_ISO_Left_Tab)
	}
	next := theButton(t, tree, "Next channel")
	onMain(func() { next.Emit("clicked") })
	if got := barShows(t, tree); got.target != mvMusic || !has("Next channel") {
		t.Errorf("the target is %d, want %d; focus on the arrow %v", got.target, mvMusic, has("Next channel"))
	}
	inView()
	onMain(func() { next.Emit("clicked") })
	if got := barShows(t, tree); got.target != mvQuiet || channelFocus(t, tree) != mvQuiet {
		t.Errorf("at the end the target is %d", got.target)
	}
	inView()
	tab(gdk.KEY_ISO_Left_Tab)
	onMain(func() { barButton(t, tree, "Done").Emit("clicked") })
	if got := moves(1); len(got) != 1 || got[0].ChannelID != mvQuiet {
		t.Errorf("moves sent %+v, want Anna to Quiet", got)
	}
	if id, ok := focused(tree); !ok {
		t.Errorf("the focus left the list (%+v)", id)
	}
}

// The bar follows the server: a target that becomes locked turns Done off,
// also when it has the focus, a target in a channel that is closed gives way
// to that one, and a removed one to the user's channel. A click on a user
// picks the channel that user is in.
func TestGTKMoveBarFollowsChanges(t *testing.T) {
	needGTK(t)
	tree, b, _, keys := moveTree(t)
	startMoving(t, tree, mvAnna)
	onMain(func() {
		press(keys, gdk.KEY_Up, 0)
		barButton(t, tree, "Done").GrabFocus()
	})
	b.Emit(bus.ChannelUpdated{Channel: bus.ChannelInfo{ID: mvStrategy, ParentID: mvGames, Name: "Strategy", Permissions: p(gumble.PermissionMove), MaxUsers: 1}})
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: mvBen, Name: "Ben", Channel: mvStrategy}, Changed: bus.UserChangeChannel})
	waitFor(t, "Done to be off", func() bool { return !barButton(t, tree, "Done").IsSensitive() })
	if got := channelFocus(t, tree); got != mvStrategy {
		t.Errorf("the focus is on %d, want the target", got)
	}
	for _, click := range []struct{ user, channel uint32 }{{mvAnna, mvLobby}, {mvBen, mvStrategy}} {
		clickOn(t, tree.userRows[click.user].root)
		waitFor(t, "the target", func() bool { return tree.moving != nil && tree.moving.target == click.channel })
		barShows(t, tree)
	}
	onMain(func() { barButton(t, tree, "Cancel").GrabFocus() })
	onMain(func() { tree.setExpanded(mvGames, false) })
	waitFor(t, "the target to give way", func() bool { return tree.moving != nil && tree.moving.target == mvGames })
	barShows(t, tree)
	b.Emit(bus.ChannelRemoved{ID: mvGames})
	waitFor(t, "the target to go back", func() bool { return tree.moving != nil && tree.moving.target == mvLobby })
	barShows(t, tree)
}

// A click on a channel while moving picks the target, not the chat.
func TestGTKMoveClickPicksNoChat(t *testing.T) {
	needGTK(t)
	tree, b, _, _ := moveTree(t)
	targets := record[bus.ChatTargetChanged](t, b)
	release := func() {
		onMain(func() {
			for _, c := range listControllers[*gtk.GestureClick](tree.channelRows[mvGames].root) {
				if c.Button() == gdk.BUTTON_PRIMARY {
					c.Emit("released", 1, 5.0, 5.0)
				}
			}
		})
	}
	startMoving(t, tree, mvAnna)
	release()
	if got := targets(0); len(got) != 0 {
		t.Errorf("a click while moving changed the chat target: %+v", got)
	}
	onMain(func() { tree.cancelMove(false) })
	release()
	if got := targets(1); len(got) != 1 {
		t.Errorf("a click after the move changed the chat target %d times, want once", len(got))
	}
}

// listControllers are w's event controllers of type T.
func listControllers[T any](w gtk.Widgetter) []T {
	var out []T
	ctrls := gtk.BaseWidget(w).ObserveControllers()
	for i := uint(0); i < ctrls.NItems(); i++ {
		if c, ok := ctrls.Item(i).Cast().(T); ok {
			out = append(out, c)
		}
	}
	return out
}

// "Move…" is offered only where the user can be moved.
func TestGTKMoveEntryOnlyWhereMovable(t *testing.T) {
	needGTK(t)
	tree, b, _, _ := moveTree(t)
	b.Emit(bus.ChannelUpdated{Channel: bus.ChannelInfo{ID: mvMusic, ParentID: mvRoot, Name: "Music", Permissions: p(gumble.PermissionEnter)}})
	time.Sleep(2 * rebuildInterval)
	onMain(func() {
		if !userMenuPerms(tree.model, mvAnna).moveTo || !userMenuPerms(tree.model, mvSelf).moveTo {
			t.Error("Move… is not offered for Anna or oneself")
		}
		if userMenuPerms(tree.model, mvCara).moveTo {
			t.Error("Move… is offered for Cara without Move in her channel")
		}
	})
}
