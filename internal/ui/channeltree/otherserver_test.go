package channeltree

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/ui/gsignaltest"
)

// numbered gives the move tree's users and channels serials from base, as
// every connection has its own, and connects to that server.
func numbered(t *testing.T, tree *Tree, b *bus.Bus, base uint64) {
	t.Helper()
	all := p(gumble.PermissionMove, gumble.PermissionEnter, gumble.PermissionWrite)
	ev := bus.Connected{SelfSession: mvSelf, Conn: base}
	for id, name := range []string{"Root", "Lobby", "Games", "Strategy"} {
		ev.Channels = append(ev.Channels, bus.ChannelInfo{ID: uint32(id), Serial: base + uint64(id), Name: name, Permissions: all})
	}
	for i, name := range []string{"me", "Anna", "Ben"} {
		ev.Users = append(ev.Users, bus.UserInfo{Session: uint32(i + 1), Serial: base + 10 + uint64(i), Name: name, Channel: mvLobby})
	}
	b.Emit(ev)
	waitFor(t, "the server", func() bool { return tree.model.userRef(mvAnna).UserSerial == base+11 && tree.userRows[mvAnna] != nil })
	onMain(func() { tree.flushRebuild() })
}

// anotherServer changes to a server with the same numbers, without a pause
// in which anything could be redrawn.
func anotherServer(t *testing.T, tree *Tree, b *bus.Bus) {
	t.Helper()
	b.Emit(bus.Disconnected{})
	numbered(t, tree, b, 200)
}

// An open context menu closes when its user leaves, also when another one
// has the session by then, and with the server; what is still chosen in it
// means the user it was opened for.
func TestGTKMenuBelongsToItsUser(t *testing.T) {
	needGTK(t)
	for _, tc := range []struct {
		name   string
		change func(tree *Tree, b *bus.Bus)
	}{
		{"another server", func(tree *Tree, b *bus.Bus) { anotherServer(t, tree, b) }},
		{"the session goes to another", func(tree *Tree, b *bus.Bus) {
			b.Emit(bus.UserRemoved{Session: mvAnna})
			b.Emit(bus.UserAdded{User: bus.UserInfo{Session: mvAnna, Serial: 300, Name: "Berta", Channel: mvLobby}})
			waitFor(t, "Berta", func() bool { return tree.model.userRef(mvAnna).UserSerial == 300 })
		}},
	} {
		tree, b, _, _ := moveTree(t)
		numbered(t, tree, b, 100)
		mutes := record[bus.UserMuteRequested](t, b)
		id := rowID{user: true, id: mvAnna}
		focusRow(t, tree, id)
		onMain(func() { tree.menuForFocused() })
		pop := shownMenu(t, tree, id)
		tc.change(tree, b)
		waitFor(t, tc.name+": the menu to close", func() bool { return tree.menu == nil })
		onMain(func() { pop.ActivateAction("ctx.mute", nil) })
		for _, m := range mutes(0) {
			if m.UserSerial != 111 {
				t.Errorf("%s: mutes %+v, not Anna", tc.name, m)
			}
		}
	}
}

// The menu of a channel closes with the server too.
func TestGTKMenuBelongsToItsChannel(t *testing.T) {
	needGTK(t)
	tree, b, _, _ := moveTree(t)
	numbered(t, tree, b, 100)
	joins := record[bus.ChannelJoinRequested](t, b)
	id := rowID{id: mvGames}
	focusRow(t, tree, id)
	onMain(func() { tree.menuForFocused() })
	pop := shownMenu(t, tree, id)
	anotherServer(t, tree, b)
	waitFor(t, "the menu to close", func() bool { return tree.menu == nil })
	onMain(func() { pop.ActivateAction("ctx.join", nil) })
	for _, j := range joins(0) {
		if j.ChannelSerial != 102 {
			t.Errorf("joins %+v, not Games of the first server", j)
		}
	}
}

// A user picked up on one server cannot be dropped on another: not on the
// channels, and nothing is asked for.
func TestGTKDragBelongsToItsServer(t *testing.T) {
	needGTK(t)
	for _, tc := range []struct {
		name  string
		away  bool
		moves int
	}{{"the same server", false, 1}, {"another server", true, 0}} {
		tree, b, _, _ := moveTree(t)
		numbered(t, tree, b, 100)
		moves := record[bus.UserMoveRequested](t, b)
		src := dragSource(t, tree, mvAnna)
		onMain(func() {
			gsignaltest.EmitDragPrepare(src)
			if tree.drag == nil {
				t.Error("the drag did not start")
			}
		})
		if tc.away {
			anotherServer(t, tree, b)
		}
		onMain(func() {
			drop := dropTargetOf(tree.channelRows[mvGames].root)
			if drop == nil {
				t.Error("no drop target on the channel")
				return
			}
			if got := gsignaltest.EmitDragEnter(drop); got != (tc.moves > 0) {
				t.Errorf("%s: the channel would take the drop: %v", tc.name, got)
			}
			if got := gsignaltest.EmitDropString(drop, "2"); got != (tc.moves > 0) {
				t.Errorf("%s: the channel took the drop: %v", tc.name, got)
			}
			tree.endDrag()
		})
		if got := moves(tc.moves); len(got) != tc.moves || tc.moves > 0 && (got[0].UserSerial != 111 || got[0].ChannelSerial != 102) {
			t.Errorf("%s: moves %+v, want %d", tc.name, got, tc.moves)
		}
	}
}

func dropTargetOf(row *gtk.ListBoxRow) *gtk.DropTarget {
	list := row.ObserveControllers()
	for i := range list.NItems() {
		if d, ok := list.Item(i).Cast().(*gtk.DropTarget); ok {
			return d
		}
	}
	return nil
}

// Moving with the keyboard ends with the server: Enter then moves nobody.
func TestGTKKeyboardMoveBelongsToItsServer(t *testing.T) {
	needGTK(t)
	tree, b, _, keys := moveTree(t)
	numbered(t, tree, b, 100)
	moves := record[bus.UserMoveRequested](t, b)
	startMoving(t, tree, mvAnna)
	anotherServer(t, tree, b)
	onMain(func() {
		if tree.moving != nil {
			t.Error("still moving Anna on the other server")
		}
		tree.channelRows[mvGames].root.GrabFocus()
		press(keys, gdk.KEY_Return, 0)
	})
	if got := moves(0); len(got) != 0 {
		t.Errorf("moves %+v", got)
	}
}
