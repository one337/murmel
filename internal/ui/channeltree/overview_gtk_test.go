package channeltree

import (
	"context"
	"testing"

	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
)

// overviewTree shows a server in a list width px wide: Root 0 with Lobby
// 1 and Games 2. One's own session 1, al (3), eve (6), gus (8) and hal
// (9) are in Lobby; bob (2) is in Games and listens to Lobby.
func overviewTree(t *testing.T, width int) (*Tree, *bus.Bus) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b := bus.New(nil)
	var tree *Tree
	var win *gtk.Window
	onMain(func() {
		win = gtk.NewWindow()
		win.SetDefaultSize(600, 400)
		tree = NewTree(ctx, b, win)
		tree.root.SetHAlign(gtk.AlignStart)
		tree.root.SetSizeRequest(width, -1)
		win.SetChild(tree.Root())
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	b.Emit(bus.Connected{
		SelfSession: 1,
		Channels:    []bus.ChannelInfo{ch(0, 0, "Root", 0), ch(1, 0, "Lobby", 0), ch(2, 0, "Games", 1)},
		Users: []bus.UserInfo{
			{Session: 1, Name: "me", Channel: 1},
			{Session: 2, Name: "bob", Channel: 2, Listening: []uint32{1}},
			{Session: 3, Name: "al", Channel: 1},
			{Session: 6, Name: "eve", Channel: 1},
			{Session: 8, Name: "gus", Channel: 1},
			{Session: 9, Name: "hal", Channel: 1},
		},
	})
	waitFor(t, "the tree to be built", func() bool {
		return len(tree.userRows) == 6 && !tree.rebuildPending && !tree.rebuildScheduled && tree.overviewWidth == width
	})
	return tree, b
}

// shownAvatars lists the names on the visible avatars of a group, a
// listener's marked with a trailing "~", and the "+N" shown after them.
func shownAvatars(w *overviewGroupWidgets) (names []string, more string) {
	for _, m := range w.minis {
		if m.box.Visible() {
			n := m.avatar.Text()
			if m.box.HasCSSClass("listener") {
				n += "~"
			}
			names = append(names, n)
		}
	}
	if w.more.Visible() {
		more = w.more.Text()
	}
	return names, more
}

func sameAvatars(t *testing.T, what string, w *overviewGroupWidgets, own bool, names []string, more string) {
	t.Helper()
	got, gotMore := shownAvatars(w)
	if w.own.box.Visible() != own || len(got) != len(names) || gotMore != more {
		t.Errorf("%s: own avatar %v, avatars %q %q; want %v, %q %q", what, w.own.box.Visible(), got, gotMore, own, names, more)
		return
	}
	for i := range names {
		if got[i] != names[i] {
			t.Errorf("%s: avatars %q, want %q", what, got, names)
			return
		}
	}
}

// A channel row shows who is in it: one's own avatar first, then the
// others up to the limit, listeners greyed out after the members, and how
// many more there are; its tooltip and description say the same.
func TestGTKChannelRowShowsWhoIsIn(t *testing.T) {
	needGTK(t)
	tree, b := overviewTree(t, 360)
	onMain(func() {
		r := tree.channelRows[1]
		// One's own avatar takes the first of the three places.
		sameAvatars(t, "Lobby", r.stack.direct, true, []string{"al", "eve"}, "+3")
		if r.here.Visible() || r.count.Visible() {
			t.Error("Lobby shows the marker or the count with the avatars")
		}
		if got, want := r.stack.tip.text, "Lobby: 5 users, including you, 1 listening"; got != want {
			t.Errorf("Lobby's avatars have the tooltip %q, want %q", got, want)
		}
		if got, want := r.text.desc, "5 users, including you, 1 listening"; got != want {
			t.Errorf("Lobby described as %q, want %q", got, want)
		}
		sameAvatars(t, "Games", tree.channelRows[2].stack.direct, false, []string{"bob"}, "")
	})
	// Laid out, one's own avatar is first, the others follow 11 px apart.
	w := tree.channelRows[1].stack.direct
	at := func(c gtk.Widgetter) float32 {
		p, _ := gtk.BaseWidget(c).ComputePoint(w.fixed, graphene.NewPointAlloc())
		return p.X()
	}
	waitFor(t, "the avatars to be laid out one after the other", func() bool {
		return at(w.own.box) == 0 && at(w.minis[1].box) == miniStepPx && at(w.minis[2].box) == 2*miniStepPx
	})
	// One listening oneself is greyed out like any listener.
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 1, Name: "me", Channel: 1, Listening: []uint32{2}}})
	waitFor(t, "Games to show one listening", func() bool {
		names, _ := shownAvatars(tree.channelRows[2].stack.direct)
		return len(names) == 2
	})
	onMain(func() {
		sameAvatars(t, "Games", tree.channelRows[2].stack.direct, false, []string{"bob", "me~"}, "")
	})
	checkRows(t, tree)
}

// A narrower list shows fewer avatars and counts the rest; one's own
// avatar stays.
func TestGTKChannelRowShowsFewerAvatarsWhenNarrow(t *testing.T) {
	needGTK(t)
	tree, _ := overviewTree(t, 360)
	onMain(func() { tree.root.SetSizeRequest(250, -1) })
	waitFor(t, "the list to be 250 px wide", func() bool { return tree.overviewWidth == 250 })
	waitFor(t, "Lobby to show only one's own avatar", func() bool {
		names, _ := shownAvatars(tree.channelRows[1].stack.direct)
		return len(names) == 0
	})
	onMain(func() {
		sameAvatars(t, "Lobby at 250 px", tree.channelRows[1].stack.direct, true, nil, "+5")
	})
	checkRows(t, tree)
}

// The avatars follow their users: a new name shows at once.
func TestGTKChannelRowAvatarsFollowTheirUsers(t *testing.T) {
	needGTK(t)
	tree, b := overviewTree(t, 360)
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 3, Name: "Albert", Channel: 1}})
	waitFor(t, "Lobby to show the new name", func() bool {
		names, _ := shownAvatars(tree.channelRows[1].stack.direct)
		return len(names) > 0 && names[0] == "Albert"
	})
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 1, Name: "myself", Channel: 1}})
	waitFor(t, "one's own avatar to show the new name", func() bool {
		return tree.channelRows[1].stack.direct.own.avatar.Text() == "myself"
	})
}

// Rows that come back when a channel is opened again show who is in them,
// and the tooltip names a renamed channel anew.
func TestGTKChannelRowShowsWhoIsInAfterChanges(t *testing.T) {
	needGTK(t)
	tree, b := overviewTree(t, 360)
	for _, what := range []string{"closed", "opened"} {
		onMain(func() { tree.channelRows[0].chevron.Emit("clicked") })
		waitFor(t, "Root to be "+what, func() bool { _, ok := tree.channelRows[1]; return ok == (what == "opened") })
	}
	onMain(func() {
		sameAvatars(t, "Lobby after opening Root again", tree.channelRows[1].stack.direct, true, []string{"al", "eve"}, "+3")
	})
	// The root channel is renamed in place (it has no siblings to sort).
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 9, Name: "hal", Channel: 0}})
	waitFor(t, "Root to show hal", func() bool { return tree.channelRows[0].stack.shows(9) })
	b.Emit(bus.ChannelUpdated{Channel: ch(0, 0, "Server", 0), Changed: bus.ChannelChangeName})
	waitFor(t, "the tooltip to name the channel anew", func() bool {
		return tree.channelRows[0].stack.tip.text == "Server: 1 user"
	})
}
