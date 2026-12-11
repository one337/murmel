package channeltree

import (
	"context"
	"testing"

	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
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
	if gotMore != "" && w.more.MarginStart() != overviewMoreGapPx {
		t.Errorf("%s: %d px before %q, want %d", what, w.more.MarginStart(), gotMore, overviewMoreGapPx)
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

// addBelowGames puts Sub 4 below Games and Deep 5 below Sub, with cy (4)
// in Sub, dee (5), fay (7) and ivy (10) in Deep, and eve listening to Sub.
func addBelowGames(t *testing.T, tree *Tree, b *bus.Bus) {
	t.Helper()
	b.Emit(bus.ChannelAdded{Channel: ch(4, 2, "Sub", 0)})
	b.Emit(bus.ChannelAdded{Channel: ch(5, 4, "Deep", 0)})
	for _, u := range []bus.UserInfo{
		{Session: 4, Name: "cy", Channel: 4}, {Session: 5, Name: "dee", Channel: 5},
		{Session: 7, Name: "fay", Channel: 5}, {Session: 10, Name: "ivy", Channel: 5},
	} {
		b.Emit(bus.UserAdded{User: u})
	}
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 6, Name: "eve", Channel: 1, Listening: []uint32{4}}})
	waitFor(t, "the sub-channels", func() bool {
		return len(tree.userRows) == 10 && len(tree.listenerRows) == 2 && !tree.rebuildPending && !tree.rebuildScheduled
	})
}

// clickChevron opens or closes channel id as the mouse does.
func clickChevron(t *testing.T, tree *Tree, id uint32, open bool) {
	t.Helper()
	onMain(func() { tree.channelRows[id].chevron.Emit("clicked") })
	waitFor(t, "the channel to open or close", func() bool { return tree.model.channels[id].expanded == open })
}

// A closed channel also shows everyone in its sub-channels, after a line:
// members first, listeners after them, one's own avatar in front when one
// is down there; opened again, the sub-channels show them themselves.
func TestGTKClosedChannelShowsWhoIsBelow(t *testing.T) {
	needGTK(t)
	tree, b := overviewTree(t, 360)
	addBelowGames(t, tree, b)
	clickChevron(t, tree, 2, false)
	onMain(func() {
		r := tree.channelRows[2]
		sameAvatars(t, "Games itself", r.stack.direct, false, []string{"bob"}, "")
		sameAvatars(t, "below Games", r.stack.sub, false, []string{"cy", "dee", "fay"}, "+2")
		if !r.stack.sep.Visible() {
			t.Error("no line before the sub-channels")
		}
		if got, want := r.stack.tip.text, "Games: 1 user, 5 in sub-channels, 1 of them listening"; got != want {
			t.Errorf("tooltip %q, want %q", got, want)
		}
	})
	checkRows(t, tree)
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 4, Name: "Cyril", Channel: 4}})
	waitFor(t, "the new name below Games", func() bool {
		names, _ := shownAvatars(tree.channelRows[2].stack.sub)
		return len(names) > 0 && names[0] == "Cyril"
	})

	// Moving opens the way to one's new channel; closed again, Games shows
	// one there.
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 1, Name: "me", Channel: 5}})
	waitFor(t, "Games to open for one's move", func() bool { return tree.model.channels[2].expanded && !tree.rebuildPending })
	clickChevron(t, tree, 2, false)
	waitFor(t, "one's own avatar below Games", func() bool { return tree.channelRows[2].stack.sub.own.box.Visible() })
	onMain(func() {
		r := tree.channelRows[2]
		sameAvatars(t, "below Games with oneself", r.stack.sub, true, []string{"Cyril", "dee"}, "+3")
		sameAvatars(t, "Lobby without oneself", tree.channelRows[1].stack.direct, false, []string{"al", "eve", "gus"}, "+2")
		if got, want := r.text.desc, "1 user, 6 in sub-channels, 1 of them listening, you are in a sub-channel"; got != want {
			t.Errorf("Games described as %q, want %q", got, want)
		}
	})
	checkRows(t, tree)

	clickChevron(t, tree, 2, true)
	waitFor(t, "Deep's row", func() bool { _, ok := tree.channelRows[5]; return ok })
	onMain(func() {
		r := tree.channelRows[2]
		if r.stack.sep.Visible() || r.stack.sub.fixed.Visible() || r.stack.sub.own.box.Visible() {
			t.Error("the opened channel still shows its sub-channels' group")
		}
		sameAvatars(t, "Sub", tree.channelRows[4].stack.direct, false, []string{"Cyril", "eve~"}, "")
		sameAvatars(t, "Deep", tree.channelRows[5].stack.direct, true, []string{"dee", "fay"}, "+1")
	})
	checkRows(t, tree)
}

// In a list of 270 px the group of the sub-channels shows one avatar, the
// channel's own group two.
func TestGTKClosedChannelShowsFewerWhenNarrow(t *testing.T) {
	needGTK(t)
	tree, b := overviewTree(t, 270)
	addBelowGames(t, tree, b)
	clickChevron(t, tree, 2, false)
	onMain(func() {
		sameAvatars(t, "below Games at 270 px", tree.channelRows[2].stack.sub, false, []string{"cy"}, "+4")
		sameAvatars(t, "Lobby at 270 px", tree.channelRows[1].stack.direct, true, []string{"al"}, "+4")
	})
	checkRows(t, tree)
}

// The setting chooses what the rows show, also while they are shown: the
// count and the marker of one's own channel, avatars of the channel only,
// or avatars with the sub-channels; the description follows.
func TestGTKOverviewFollowsTheSetting(t *testing.T) {
	needGTK(t)
	tree, b := overviewTree(t, 360)
	st := settings.NewMemory()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	onMain(func() { tree.UseSettings(ctx, st) })
	addBelowGames(t, tree, b)
	clickChevron(t, tree, 2, false)
	for _, c := range []struct {
		value, lobby, games string
		avatars, sub        bool
	}{
		{"count", "5 users, you are here", "1 user", false, false},
		{"channel", "5 users, including you, 1 listening", "1 user", true, false},
		{"subtree", "5 users, including you, 1 listening", "1 user, 5 in sub-channels, 1 of them listening", true, true},
	} {
		onMain(func() { st.SetChannelUsers(c.value) })
		onMain(func() {
			lobby, games := tree.channelRows[1], tree.channelRows[2]
			if lobby.text.desc != c.lobby || games.text.desc != c.games {
				t.Errorf("%s: Lobby %q, Games %q; want %q, %q", c.value, lobby.text.desc, games.text.desc, c.lobby, c.games)
			}
			if lobby.stack.box.Visible() != c.avatars || lobby.here.Visible() == c.avatars || lobby.count.Visible() == c.avatars {
				t.Errorf("%s: avatars %v, marker %v, count %v", c.value, lobby.stack.box.Visible(), lobby.here.Visible(), lobby.count.Visible())
			}
			if sep := games.stack.box.Visible() && games.stack.sep.Visible(); sep != c.sub {
				t.Errorf("%s: line before the sub-channels %v, want %v", c.value, sep, c.sub)
			}
		})
		checkRows(t, tree)
	}
	// Ended with its context, the tree no longer follows the setting.
	cancel()
	waitFor(t, "the setting to be let go", func() bool { // runs on the main loop
		st.SetChannelUsers("count")
		mode := tree.overview
		tree.setOverview(overviewSubtree)
		st.SetChannelUsers("subtree")
		return mode == overviewSubtree
	})
}

// The line between a closed channel's own group and its sub-channels'
// group only stands between two groups that show someone: not before the
// sub-channels when the channel itself is empty, not after the channel's
// own group when no one is below.
func TestGTKOverviewLineOnlyBetweenTwoGroups(t *testing.T) {
	needGTK(t)
	tree, b := overviewTree(t, 360)
	// Games (bob) gets an empty sub-channel; Root (no one of its own) is
	// closed below.
	b.Emit(bus.ChannelAdded{Channel: ch(3, 2, "Empty", 0)})
	waitFor(t, "the sub-channel", func() bool { _, ok := tree.channelRows[3]; return ok && !tree.rebuildPending })
	clickChevron(t, tree, 2, false)
	onMain(func() {
		r := tree.channelRows[2]
		if !r.stack.direct.showsAnyone() || r.stack.sub.showsAnyone() {
			t.Error("Games: want its own group and no one below")
		}
		if r.stack.sep.Visible() {
			t.Error("Games: a line after its own group with no one below")
		}
	})
	clickChevron(t, tree, 0, false)
	onMain(func() {
		r := tree.channelRows[0]
		if r.stack.direct.showsAnyone() || !r.stack.sub.showsAnyone() {
			t.Error("Root: want no group of its own and everyone below")
		}
		if r.stack.sep.Visible() {
			t.Error("Root: a line before the sub-channels with no one in Root itself")
		}
	})
	// Someone joins Root: now both groups show someone, with the line.
	b.Emit(bus.UserAdded{User: bus.UserInfo{Session: 20, Name: "zoe", Channel: 0}})
	waitFor(t, "the line in Root", func() bool { return tree.channelRows[0].stack.sep.Visible() })
	checkRows(t, tree)
}
