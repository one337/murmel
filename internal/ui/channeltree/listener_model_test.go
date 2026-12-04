package channeltree

import (
	"slices"
	"testing"

	"github.com/one337/murmel/internal/bus"
)

// listenerWorld: root 0 with Lobby 1 and Games 2; one's own session 1 is
// in Lobby and listens to Games, bob (2) is in Games and listens to Lobby,
// al (3) is in Lobby.
func listenerWorld() *treeModel {
	m := newTreeModel()
	m.apply(bus.Connected{
		SelfSession: 1,
		Channels:    []bus.ChannelInfo{ch(0, 0, "Root", 0), ch(1, 0, "Lobby", 0), ch(2, 0, "Games", 1)},
		Users: []bus.UserInfo{
			{Session: 1, Name: "me", Channel: 1, Listening: []uint32{2}},
			{Session: 2, Name: "bob", Channel: 2, Listening: []uint32{1}},
			{Session: 3, Name: "al", Channel: 1},
		},
	})
	return m
}

func sameWalk(t *testing.T, what string, got, want []entry) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: walk\n%+v\nwant\n%+v", what, got, want)
	}
}

// Listeners are shown in the channel they listen to, above its users and
// ordered like them; a closed channel hides them; they are not among the
// channel's users.
func TestListenersInTheWalk(t *testing.T) {
	m := listenerWorld()
	sameWalk(t, "connected", m.walk(), []entry{
		{entryChannel, 0, 0, 0},
		{entryChannel, 1, 1, 0},
		{entryListener, 2, 2, 1},
		{entryUser, 3, 2, 0},
		{entryUser, 1, 2, 0},
		{entryChannel, 2, 1, 0},
		{entryListener, 1, 2, 2},
		{entryUser, 2, 2, 0},
	})
	if n := m.channels[1]; len(n.users) != 2 || !slices.Equal(n.listeners, []uint32{2}) {
		t.Errorf("Lobby has users %v and listeners %v, want 2 users and [2]", n.users, n.listeners)
	}
	m.channels[1].expanded = false
	sameWalk(t, "Lobby closed", m.walk(), []entry{
		{entryChannel, 0, 0, 0},
		{entryChannel, 1, 1, 0},
		{entryChannel, 2, 1, 0},
		{entryListener, 1, 2, 2},
		{entryUser, 2, 2, 0},
	})
}

// Starting and stopping to listen change the tree; a change of anything
// else does not, and moving leaves listening as it is.
func TestListenerChanges(t *testing.T) {
	m := listenerWorld()
	al := m.users[3]
	al.Listening = []uint32{2}
	if !m.apply(bus.UserUpdated{User: al, Changed: bus.UserChangeListening}) {
		t.Error("starting to listen did not change the tree")
	}
	if got := m.channels[2].listeners; !slices.Equal(got, []uint32{3, 1}) {
		t.Errorf("Games has listeners %v, want [3 1] (al, me)", got)
	}
	al.Recording = true
	if m.apply(bus.UserUpdated{User: al, Changed: bus.UserChangeRecording}) {
		t.Error("recording changed the tree")
	}
	al.Listening = nil
	if !m.apply(bus.UserUpdated{User: al, Changed: bus.UserChangeListening}) {
		t.Error("stopping to listen did not change the tree")
	}
	if got := m.channels[2].listeners; !slices.Equal(got, []uint32{1}) {
		t.Errorf("Games has listeners %v, want [1]", got)
	}
	bob := m.users[2]
	bob.Channel = 0
	m.apply(bus.UserUpdated{User: bob, Changed: bus.UserChangeChannel})
	if !m.isListening(2, 1) {
		t.Error("bob no longer listens to Lobby after moving")
	}
}

// A listener who leaves the server, and a channel that goes, take their
// listener entries with them.
func TestListenersGoWithUserAndChannel(t *testing.T) {
	m := listenerWorld()
	if !m.apply(bus.UserRemoved{Session: 2}) {
		t.Error("removing bob did not change the tree")
	}
	if m.isListening(2, 1) {
		t.Error("bob still listens to Lobby after leaving")
	}
	m.apply(bus.ChannelRemoved{ID: 2})
	if got := m.users[1].Listening; len(got) != 0 {
		t.Errorf("after Games went one listens to %v, want nothing", got)
	}
	m.apply(bus.ChannelAdded{Channel: ch(2, 0, "Games", 1)})
	if m.isListening(1, 2) {
		t.Error("a new channel with the old ID shows the old listener")
	}
}

// A listener known before the channel they listen to is shown once the
// channel arrives.
func TestListenerBeforeTheChannel(t *testing.T) {
	m := newTreeModel()
	m.apply(bus.Connected{
		SelfSession: 1,
		Channels:    []bus.ChannelInfo{ch(0, 0, "Root", 0)},
		Users:       []bus.UserInfo{{Session: 2, Name: "bob", Channel: 0, Listening: []uint32{5}}},
	})
	if !m.apply(bus.ChannelAdded{Channel: ch(5, 0, "Late", 0)}) {
		t.Error("the new channel did not change the tree")
	}
	if !m.isListening(2, 5) {
		t.Error("bob is not shown as listening to the channel that arrived")
	}
}
