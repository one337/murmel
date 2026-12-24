package channeltree

import (
	"context"
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
)

// listenModel is a server where one (session 1) is in Lobby (1) and
// listens to Games (2); Quiet (3) has the permissions quiet (nil:
// unknown). listeners is whether the server supports listening in.
func listenModel(quiet *int, listeners bool) *treeModel {
	m := newTreeModel()
	m.apply(bus.Connected{
		SelfSession:      1,
		ChannelListeners: listeners,
		Channels:         listenChannels(quiet),
		Users:            []bus.UserInfo{{Session: 1, Name: "me", Channel: 1, Listening: []uint32{2}}},
	})
	return m
}

func listenChannels(quiet *int) []bus.ChannelInfo {
	q := ch(3, 0, "Quiet", 2)
	q.Permissions = quiet
	return []bus.ChannelInfo{ch(0, 0, "Root", 0), ch(1, 0, "Lobby", 0), ch(2, 0, "Games", 1), q}
}

// The channel menu offers to listen in on another channel, enabled unless
// the permissions are known to lack Listen; to stop where one listens
// already, always enabled; nothing in one's own channel or on a server
// without listening in.
func TestListenMenuEntry(t *testing.T) {
	without := p(gumble.PermissionEnter, gumble.PermissionSpeak)
	with := p(gumble.PermissionEnter, gumble.PermissionListen)
	for _, c := range []struct {
		name      string
		quiet     *int
		listeners bool
		channel   uint32
		entry     listenEntry
		enabled   bool
	}{
		{"unknown permissions", nil, true, 3, listenStart, true},
		{"with Listen", with, true, 3, listenStart, true},
		{"without Listen", without, true, 3, listenStart, false},
		{"own channel", with, true, 1, listenNone, false},
		{"listening already", without, true, 2, listenStop, true},
		{"server without listening in", with, false, 3, listenNone, false},
	} {
		st := channelMenuPerms(listenModel(c.quiet, c.listeners), c.channel)
		if st.listenEntry != c.entry || st.listen != c.enabled {
			t.Errorf("%s: entry %d enabled %v, want %d %v", c.name, st.listenEntry, st.listen, c.entry, c.enabled)
		}
	}
}

// A channel the user may not enter for want of its password grants
// nothing, Enter and Listen included; joining and listening in stay
// offered there, and grey out once the password is given and the rights
// are still missing.
func TestMenuEntriesWherePasswordIsMissing(t *testing.T) {
	m := listenModel(p(), true)
	quiet := m.channels[3].info
	quiet.PasswordNeeded = true
	m.apply(bus.ChannelUpdated{Channel: quiet, Changed: bus.ChannelChangeEnter})
	if st := channelMenuPerms(m, 3); st.listenEntry != listenStart || !st.listen || !st.join {
		t.Errorf("password missing: entry %d enabled %v, join %v, want start, enabled, join enabled", st.listenEntry, st.listen, st.join)
	}
	quiet.PasswordNeeded = false
	m.apply(bus.ChannelUpdated{Channel: quiet, Changed: bus.ChannelChangeEnter})
	if st := channelMenuPerms(m, 3); st.listenEntry != listenStart || st.listen || st.join {
		t.Errorf("password given, no Listen or Enter: entry %d enabled %v, join %v, want start, greyed, join greyed", st.listenEntry, st.listen, st.join)
	}
}

// lockedAbove is listenModel's server with Den (4) in Quiet and Nook (5)
// in Den, where one may do nothing; Quiet needs its password.
func lockedAbove() []bus.ChannelInfo {
	chs := listenChannels(p())
	chs[3].PasswordNeeded = true
	den, nook := ch(4, 3, "Den", 0), ch(5, 4, "Nook", 0)
	den.Permissions, nook.Permissions = p(), p()
	return append(chs, den, nook)
}

// Joining a channel below one that needs its password and listening in
// there stay offered, as in that one; they grey out once the password is
// given and the rights are still missing, and where no channel above needs
// one.
func TestJoinBelowAChannelThatNeedsItsPassword(t *testing.T) {
	m := newTreeModel()
	m.apply(bus.Connected{SelfSession: 1, ChannelListeners: true, Channels: lockedAbove(),
		Users: []bus.UserInfo{{Session: 1, Name: "me", Channel: 1}}})
	for _, id := range []uint32{3, 4, 5} {
		if st := channelMenuPerms(m, id); !st.join || !st.listen {
			t.Errorf("channel %d: Join %v, Listen %v, want both offered", id, st.join, st.listen)
		}
	}
	if channelMenuPerms(m, 2).join {
		t.Error("a channel elsewhere without Enter: Join offered")
	}
	if channelMenuPerms(m, 9).join {
		t.Error("an unknown channel: Join offered")
	}
	quiet := m.channels[3].info
	quiet.PasswordNeeded = false
	m.apply(bus.ChannelUpdated{Channel: quiet, Changed: bus.ChannelChangeEnter})
	for _, id := range []uint32{3, 4, 5} {
		if st := channelMenuPerms(m, id); st.join || st.listen {
			t.Errorf("channel %d with the password given and no rights: Join %v, Listen %v offered", id, st.join, st.listen)
		}
	}
}

// Channels a server puts below each other in a circle end the search for
// a channel that needs its password.
func TestJoinBelowEndsInACircle(t *testing.T) {
	m := newTreeModel()
	m.apply(bus.Connected{SelfSession: 1, Channels: lockedAbove(),
		Users: []bus.UserInfo{{Session: 1, Name: "me", Channel: 1}}})
	m.channels[4].info.ParentID = 5
	if channelMenuPerms(m, 5).join {
		t.Error("Join offered in a circle where no channel needs a password")
	}
}

// The menu's "Join" on a channel below one that needs its password asks
// to join, like a double-click there.
func TestGTKJoinBelowAChannelThatNeedsItsPassword(t *testing.T) {
	needGTK(t)
	tree, b := listenTree(t, p(), true)
	b.Emit(bus.Connected{SelfSession: 1, ChannelListeners: true, Channels: lockedAbove(),
		Users: []bus.UserInfo{{Session: 1, Name: "me", Channel: 1}}})
	waitFor(t, "the channel below", func() bool {
		return tree.channelRows[4] != nil && !tree.rebuildPending && !tree.rebuildScheduled
	})
	joins := record[bus.ChannelJoinRequested](t, b)
	pop, _ := channelMenuOf(t, tree, 4)
	onMain(func() { pop.ActivateAction("ctx.join", nil) })
	if got := joins(1); len(got) != 1 || got[0].ChannelID != 4 {
		t.Errorf("Join sent %+v, want channel 4", got)
	}
	closeMenu(t, tree, pop)
}

// Before the own user is known, nothing is offered.
func TestListenMenuEntryNeedsSelf(t *testing.T) {
	m := newTreeModel()
	m.apply(bus.Connected{ChannelListeners: true, Channels: listenChannels(nil)})
	if st := channelMenuPerms(m, 3); st.listenEntry != listenNone {
		t.Errorf("entry %d without the own user", st.listenEntry)
	}
}

// One listening to the own channel (moved into a channel one listened
// to) can stop it there.
func TestListenMenuStopInOwnChannel(t *testing.T) {
	m := newTreeModel()
	m.apply(bus.Connected{
		SelfSession: 1, ChannelListeners: true, Channels: listenChannels(nil),
		Users: []bus.UserInfo{{Session: 1, Name: "me", Channel: 2, Listening: []uint32{2}}},
	})
	if st := channelMenuPerms(m, 2); st.listenEntry != listenStop || !st.listen {
		t.Errorf("entry %d enabled %v, want stop", st.listenEntry, st.listen)
	}
}

// listenTree shows listenModel's server in a window.
func listenTree(t *testing.T, quiet *int, listeners bool) (*Tree, *bus.Bus) {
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
		SelfSession:      1,
		ChannelListeners: listeners,
		Channels:         listenChannels(quiet),
		Users:            []bus.UserInfo{{Session: 1, Name: "me", Channel: 1, Listening: []uint32{2}}},
	})
	waitFor(t, "the tree to be built", func() bool {
		return len(tree.userRows) == 1 && len(tree.listenerRows) == 1 && !tree.rebuildPending && !tree.rebuildScheduled
	})
	return tree, b
}

// menuActions lists the actions of a menu's entries, in order.
func menuActions(pop *gtk.PopoverMenu) []string {
	var out []string
	var walk func(m gio.MenuModeller)
	walk = func(m gio.MenuModeller) {
		model := gio.BaseMenuModel(m)
		for i := 0; i < model.NItems(); i++ {
			if v := model.ItemAttributeValue(i, "action", nil); v != nil {
				out = append(out, v.String())
			}
			for _, link := range []string{"section", "submenu"} {
				if sub := model.ItemLink(i, link); sub != nil {
					walk(sub)
				}
			}
		}
	}
	walk(pop.MenuModel())
	return out
}

// channelMenuOf opens a channel's menu with the keyboard (Menu key) and
// returns the actions of its entries.
func channelMenuOf(t *testing.T, tree *Tree, id uint32) (*gtk.PopoverMenu, []string) {
	t.Helper()
	focusRow(t, tree, rowID{id: id})
	onMain(func() { tree.menuForFocused() })
	pop := shownMenu(t, tree, rowID{id: id})
	var acts []string
	onMain(func() { acts = menuActions(pop) })
	return pop, acts
}

func closeMenu(t *testing.T, tree *Tree, pop *gtk.PopoverMenu) {
	t.Helper()
	onMain(func() { pop.Popdown() })
	waitFor(t, "the menu to close", func() bool { return tree.menu == nil })
}

// "Listen" follows "Join" in another channel's menu and asks to listen in;
// it is greyed out only where the permissions lack Listen.
func TestGTKChannelMenuListen(t *testing.T) {
	needGTK(t)
	for _, c := range []struct {
		name  string
		quiet *int
		sends bool
	}{
		{"unknown permissions", nil, true},
		{"with Listen", p(gumble.PermissionEnter, gumble.PermissionListen), true},
		{"without Listen", p(gumble.PermissionEnter), false},
	} {
		tree, b := listenTree(t, c.quiet, true)
		starts := record[bus.ListeningStartRequested](t, b)
		pop, acts := channelMenuOf(t, tree, 3)
		if i := slices.Index(acts, "ctx.listen"); i < 1 || acts[i-1] != "ctx.join" {
			t.Errorf("%s: menu %v has no Listen after Join", c.name, acts)
		}
		if slices.Contains(acts, "ctx.stop-listening") {
			t.Errorf("%s: menu %v offers to stop", c.name, acts)
		}
		onMain(func() { pop.ActivateAction("ctx.listen", nil) })
		got := starts(1)
		switch {
		case c.sends && (len(got) != 1 || got[0].ChannelID != 3):
			t.Errorf("%s: Listen sent %+v, want channel 3", c.name, got)
		case !c.sends && len(got) != 0:
			t.Errorf("%s: greyed-out Listen sent %+v", c.name, got)
		}
		closeMenu(t, tree, pop)
	}
}

// A channel one listens to offers "Stop Listening" instead; one's own
// channel and a server without listening in offer neither.
func TestGTKChannelMenuStopAndNone(t *testing.T) {
	needGTK(t)
	tree, b := listenTree(t, p(gumble.PermissionEnter), true)
	stops := record[bus.ListeningStopRequested](t, b)
	pop, acts := channelMenuOf(t, tree, 2)
	if !slices.Contains(acts, "ctx.stop-listening") || slices.Contains(acts, "ctx.listen") {
		t.Errorf("menu of a channel one listens to: %v", acts)
	}
	onMain(func() { pop.ActivateAction("ctx.stop-listening", nil) })
	if got := stops(1); len(got) != 1 || !slices.Equal(got[0].Channels, []bus.ChannelRef{{ChannelID: 2}}) {
		t.Errorf("Stop Listening sent %+v, want channel 2", got)
	}
	closeMenu(t, tree, pop)

	pop, acts = channelMenuOf(t, tree, 1)
	if slices.Contains(acts, "ctx.listen") || slices.Contains(acts, "ctx.stop-listening") {
		t.Errorf("own channel's menu: %v", acts)
	}
	closeMenu(t, tree, pop)

	old, _ := listenTree(t, nil, false)
	pop, acts = channelMenuOf(t, old, 3)
	if slices.Contains(acts, "ctx.listen") {
		t.Errorf("menu on a server without listening in: %v", acts)
	}
	if want := []string{"ctx.join", "ctx.create-sub", "ctx.edit", "ctx.remove"}; !slices.Equal(acts, want) {
		t.Errorf("menu %v, want the entries as before %v", acts, want)
	}
	closeMenu(t, old, pop)
}
