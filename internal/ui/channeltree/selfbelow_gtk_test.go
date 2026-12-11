package channeltree

import (
	"context"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
)

// selfBelowTree shows Root 0 with Lobby 1 (al 3), Games 2 > Team 3 (bob 2)
// > Sprint 4 (oneself, eve 6), with the settings st.
func selfBelowTree(t *testing.T, st settings.Settings) (*Tree, *bus.Bus) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b := bus.New(nil)
	var tree *Tree
	var win *gtk.Window
	onMain(func() {
		win = gtk.NewWindow()
		win.SetDefaultSize(400, 600)
		tree = NewTree(ctx, b, win)
		tree.UseSettings(ctx, st)
		win.SetChild(tree.Root())
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	b.Emit(bus.Connected{
		SelfSession: 6,
		Channels: []bus.ChannelInfo{ch(0, 0, "Root", 0), ch(1, 0, "Lobby", 0), ch(2, 0, "Games", 1),
			ch(3, 2, "Team", 0), ch(4, 3, "Sprint", 0)},
		Users: []bus.UserInfo{
			{Session: 3, Name: "al", Channel: 1},
			{Session: 2, Name: "bob", Channel: 3},
			{Session: 6, Name: "eve", Channel: 4},
		},
	})
	waitFor(t, "the tree to be built", func() bool {
		return len(tree.userRows) == 3 && !tree.rebuildPending && !tree.rebuildScheduled
	})
	return tree, b
}

// selfMarks lists the rows tinted as hiding one's own channel, and the row
// of one's own channel, as "Team (below)" or "Sprint (here)".
func selfMarks(t *Tree) string {
	var out []string
	for _, id := range t.listOrder() {
		if id.user {
			continue
		}
		r := t.channelRows[id.id]
		switch {
		case r.root.HasCSSClass("self-below"):
			out = append(out, t.rowName(id)+" (below)")
		case r.root.HasCSSClass("current-channel"):
			out = append(out, t.rowName(id)+" (here)")
		}
	}
	return strings.Join(out, " ")
}

// TestGTKOwnChannelShowsThroughClosedChannels: while one's own channel is
// hidden in closed channels, the first of them from Root (the one that
// shows) is tinted and tells screen readers that one is in a sub-channel,
// with every kind of user overview; opening it again, or moving to a
// channel that shows, takes the mark away. One's own small avatar has no
// ring of its own.
func TestGTKOwnChannelShowsThroughClosedChannels(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	tree, b := selfBelowTree(t, st)
	expect := func(what, want string) {
		t.Helper()
		var got string
		waitFor(t, what+": "+want, func() bool {
			got = selfMarks(tree)
			return got == want && !tree.rebuildPending && !tree.rebuildScheduled
		})
	}
	chevron := func(id uint32) { onMain(func() { tree.channelRows[id].chevron.Emit("clicked") }) }
	expect("everything open", "Sprint (here)")
	onMain(func() {
		for id, r := range tree.channelRows {
			for _, m := range append([]*miniAvatar{r.stack.direct.own, r.stack.sub.own}, r.stack.direct.minis...) {
				if m.box.HasCSSClass("own") {
					t.Errorf("channel %d: an avatar has a ring of its own", id)
				}
			}
		}
	})

	chevron(3) // close Team
	expect("Team closed", "Team (below)")
	for _, mode := range []string{"count", "channel", "subtree"} {
		onMain(func() { st.SetChannelUsers(mode) })
		waitFor(t, "Team described in "+mode, func() bool {
			return strings.Contains(tree.channelRows[3].text.desc, "you are in a sub-channel")
		})
		onMain(func() {
			if n := strings.Count(tree.channelRows[3].text.desc, "you are in a sub-channel"); n != 1 {
				t.Errorf("%s: Team described as %q", mode, tree.channelRows[3].text.desc)
			}
			if strings.Contains(tree.channelRows[2].text.desc, "you are in a sub-channel") {
				t.Errorf("%s: Games (open) described as %q", mode, tree.channelRows[2].text.desc)
			}
		})
	}
	chevron(2) // close Games: Team is hidden in it
	expect("Games closed", "Games (below)")
	chevron(2)
	expect("Games open again, Team still closed", "Team (below)")
	chevron(0)
	expect("Root closed", "Root (below)")
	chevron(0)
	chevron(3)
	expect("everything open again", "Sprint (here)")
	onMain(func() {
		for id, r := range tree.channelRows {
			if strings.Contains(r.text.desc, "you are in a sub-channel") {
				t.Errorf("channel %d still described as %q", id, r.text.desc)
			}
		}
	})

	// Moving to Lobby while Team is closed: Lobby shows, nothing is tinted
	// as hiding one's own channel.
	chevron(3)
	expect("Team closed again", "Team (below)")
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 6, Name: "eve", Channel: 1}})
	expect("in Lobby", "Lobby (here)")
}
