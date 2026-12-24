package channeltree

import (
	"context"
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
)

// listenerTree shows listenerWorld's server in a window: one's own session
// 1 in Lobby listening to Games, bob (2) in Games listening to Lobby, al
// (3) in Lobby.
func listenerTree(t *testing.T) (*Tree, *bus.Bus, *gtk.Window) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b := bus.New(nil)
	var tree *Tree
	var win *gtk.Window
	onMain(func() {
		win = gtk.NewWindow()
		win.SetDefaultSize(320, 600)
		tree = NewTree(ctx, b, win)
		win.SetChild(tree.Root())
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	b.Emit(bus.Connected{
		SelfSession: 1,
		Channels:    []bus.ChannelInfo{ch(0, 0, "Root", 0), ch(1, 0, "Lobby", 0), ch(2, 0, "Games", 1)},
		Users: []bus.UserInfo{
			{Session: 1, Name: "me", Channel: 1, Listening: []uint32{2}},
			{Session: 2, Name: "bob", Channel: 2, Listening: []uint32{1}},
			{Session: 3, Name: "al", Channel: 1},
		},
	})
	waitFor(t, "the tree to be built", func() bool {
		return len(tree.userRows) == 3 && len(tree.listenerRows) == 2 && !tree.rebuildPending && !tree.rebuildScheduled
	})
	return tree, b, win
}

// listenerIcons lists the icon names a listener row shows (the invisible
// twin of the channel chevron left out).
func listenerIcons(r *listenerRowWidgets) []string {
	var names []string
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		if _, ok := w.(*gtk.Button); ok {
			return
		}
		if img, ok := w.(*gtk.Image); ok {
			if img.IconName() != "" && img.Visible() {
				names = append(names, img.IconName())
			}
			return
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(c)
		}
	}
	walk(r.box)
	return names
}

// A listener's row shows the greyed-out avatar, the dimmed name, the ear
// and nothing about muting; it says for assistive technologies and in its
// tooltip that the user listens; one's own row is marked as such. The
// channel counts only the users in it.
func TestGTKListenerRowShowsTheListener(t *testing.T) {
	needGTK(t)
	tree, _, _ := listenerTree(t)
	checkListMatchesModel(t, tree)
	checkRows(t, tree)
	onMain(func() {
		bob := tree.listenerRows[listenerKey{2, 1}]
		if bob == nil {
			t.Fatal("no row for bob listening to Lobby")
		}
		if got := listenerIcons(bob); len(got) != 1 || got[0] != "listen-symbolic" {
			t.Errorf("bob's listener row shows icons %v, want only listen-symbolic", got)
		}
		if !bob.root.HasCSSClass("listener-row") || !bob.avatar.HasCSSClass("listener-avatar") ||
			!bob.name.HasCSSClass("dimmed") || !bob.name.HasCSSClass("user-name") {
			t.Error("bob's listener row lacks its style classes")
		}
		if bob.root.HasCSSClass("self-user") {
			t.Error("bob's listener row is marked as one's own")
		}
		if want := "bob is listening in on this channel"; bob.text.desc != want || bob.tip.text != want || bob.text.name != "bob" {
			t.Errorf("bob's listener row: name %q, description %q, tooltip %q; want bob, %q", bob.text.name, bob.text.desc, bob.tip.text, want)
		}
		if bob.depth != 1 {
			t.Errorf("bob's listener row at depth %d, want that of Lobby (1)", bob.depth)
		}
		me := tree.listenerRows[listenerKey{1, 2}]
		if me == nil {
			t.Fatal("no row for one listening to Games")
		}
		if !me.root.HasCSSClass("self-user") || me.text.desc != "You are listening in on this channel" {
			t.Errorf("one's own listener row: self %v, description %q", me.root.HasCSSClass("self-user"), me.text.desc)
		}
		if got := tree.channelRows[1].count.Text(); got != "2" {
			t.Errorf("Lobby counts %q users, want 2 (bob only listens)", got)
		}
	})
}

// The row follows the listener: recording shows, a new name is shown, a
// move to another channel leaves the row, stopping to listen, leaving and
// the channel going take it away.
func TestGTKListenerRowFollowsTheListener(t *testing.T) {
	needGTK(t)
	tree, b, _ := listenerTree(t)
	bob := tree.model.users[2]
	bob.Recording = true
	bob.Name = "bobby"
	b.Emit(bus.UserUpdated{User: bob, Changed: bus.UserChangeRecording | bus.UserChangeName})
	waitFor(t, "bob's new name", func() bool { return tree.listenerRows[listenerKey{2, 1}].name.Text() == "bobby" })
	onMain(func() {
		r := tree.listenerRows[listenerKey{2, 1}]
		if got := listenerIcons(r); len(got) != 2 || got[0] != "media-record-symbolic" || got[1] != "listen-symbolic" {
			t.Errorf("recording listener shows %v, want [media-record-symbolic listen-symbolic]", got)
		}
		if r.recording.TooltipText() != "Recording" || r.text.desc != "bobby is listening in on this channel, recording" {
			t.Errorf("recording listener: tooltip %q, description %q", r.recording.TooltipText(), r.text.desc)
		}
	})

	bob.Channel = 0
	b.Emit(bus.UserUpdated{User: bob, Changed: bus.UserChangeChannel})
	waitFor(t, "bob's move", func() bool { return !tree.rebuildPending && !tree.rebuildScheduled && tree.model.users[2].Channel == 0 })
	if !hasListenerRow(tree, 2, 1) {
		t.Error("bob's listener row went when he moved")
	}
	checkListMatchesModel(t, tree)

	bob.Listening = nil
	b.Emit(bus.UserUpdated{User: bob, Changed: bus.UserChangeListening})
	waitFor(t, "bob to stop listening", func() bool { return !hasListenerRowOnMain(tree, 2, 1) })
	checkListMatchesModel(t, tree)

	b.Emit(bus.ChannelRemoved{ID: 2})
	waitFor(t, "Games to go", func() bool { return !hasListenerRowOnMain(tree, 1, 2) })
	b.Emit(bus.UserAdded{User: bus.UserInfo{Session: 4, Name: "eve", Channel: 0, Listening: []uint32{1}}})
	waitFor(t, "eve's listener row", func() bool { return hasListenerRowOnMain(tree, 4, 1) })
	b.Emit(bus.UserRemoved{Session: 4})
	waitFor(t, "eve to leave", func() bool { return !hasListenerRowOnMain(tree, 4, 1) })
	settle(t, tree)
	checkListMatchesModel(t, tree)
	checkRows(t, tree)
}

func hasListenerRow(tree *Tree, session, channel uint32) (ok bool) {
	onMain(func() { ok = hasListenerRowOnMain(tree, session, channel) })
	return ok
}

func hasListenerRowOnMain(tree *Tree, session, channel uint32) bool {
	_, ok := tree.listenerRows[listenerKey{session, channel}]
	return ok
}

// One's own listener row offers to stop listening; another user's offers
// that user's menu.
func TestGTKListenerMenus(t *testing.T) {
	needGTK(t)
	tree, b, _ := listenerTree(t)
	stops := record[bus.ListeningStopRequested](t, b)

	own := listenerRowID(1, 2)
	focusRow(t, tree, own)
	onMain(func() { tree.menuForFocused() })
	pop := shownMenu(t, tree, own)
	onMain(func() {
		if !pop.ActivateAction("ctx.stop-listening", nil) {
			t.Error("one's own listener menu has no stop-listening entry")
		}
	})
	if got := stops(1); len(got) != 1 || !slices.Equal(got[0].Channels, []bus.ChannelRef{{ChannelID: 2}}) {
		t.Errorf("stop listening sent %+v, want channel 2", got)
	}
	onMain(func() { pop.Popdown() })
	waitFor(t, "the menu to close", func() bool { return tree.menu == nil })

	other := listenerRowID(2, 1)
	focusRow(t, tree, other)
	onMain(func() { tree.menuForFocused() })
	pop = shownMenu(t, tree, other)
	onMain(func() {
		if pop.ActivateAction("ctx.stop-listening", nil) {
			t.Error("bob's listener menu offers to stop listening")
		}
		if !pop.ActivateAction("ctx.message", nil) {
			t.Error("bob's listener menu is not his user menu")
		}
		pop.Popdown()
	})
}

// A click on a listener's row opens the conversation with the user and
// marks that row; Left goes to the channel listened to.
func TestGTKListenerRowClickAndKeys(t *testing.T) {
	needGTK(t)
	tree, b, _ := listenerTree(t)
	targets := record[bus.ChatTargetChanged](t, b)
	id := listenerRowID(2, 1)
	clickRow(t, tree, id)
	if got := targets(1); len(got) != 1 || got[0].Session != 2 {
		t.Errorf("clicking bob's listener row sent %+v, want session 2", got)
	}
	onMain(func() {
		if !tree.hasTarget || tree.target != id {
			t.Errorf("the chat target mark is on %+v, want %+v", tree.target, id)
		}
	})
	focusRow(t, tree, id)
	onMain(func() { tree.sideways(false) })
	if got, ok := focused(tree); !ok || got != (rowID{id: 1}) {
		t.Errorf("Left on bob's listener row focused %+v, want Lobby", got)
	}
}
