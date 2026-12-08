package channeltree

import (
	"slices"
	"testing"

	"github.com/one337/murmel/internal/bus"
)

// overviewWorld: Root 0 with Lobby 1 and Games 2; Games has Sub 4, Sub has
// Deep 5. One's own session 1 and al (3) and eve (6) are in Lobby; bob (2)
// is in Games and listens to Lobby; cy (4) is in Sub and listens to Games
// and Deep; dee (5) and fay (7) are in Deep, fay listens to Sub; eve
// listens to Sub; gus (8) is in Lobby and listens to Sub and Deep.
func overviewWorld() *treeModel {
	m := newTreeModel()
	m.apply(bus.Connected{
		SelfSession: 1,
		Channels: []bus.ChannelInfo{ch(0, 0, "Root", 0), ch(1, 0, "Lobby", 0), ch(2, 0, "Games", 1),
			ch(4, 2, "Sub", 0), ch(5, 4, "Deep", 0)},
		Users: []bus.UserInfo{
			{Session: 1, Name: "me", Channel: 1},
			{Session: 2, Name: "bob", Channel: 2, Listening: []uint32{1}},
			{Session: 3, Name: "al", Channel: 1},
			{Session: 4, Name: "cy", Channel: 4, Listening: []uint32{2, 5}},
			{Session: 5, Name: "dee", Channel: 5},
			{Session: 6, Name: "eve", Channel: 1, Listening: []uint32{4}},
			{Session: 7, Name: "fay", Channel: 5, Listening: []uint32{4}},
			{Session: 8, Name: "gus", Channel: 1, Listening: []uint32{4, 5}},
		},
	})
	return m
}

func members(ss ...uint32) []person {
	out := make([]person, len(ss))
	for i, s := range ss {
		out[i] = person{session: s}
	}
	return out
}

func listeners(ss ...uint32) []person {
	out := members(ss...)
	for i := range out {
		out[i].listener = true
	}
	return out
}

func sameGroup(t *testing.T, what string, got overviewGroup, people []person, nMembers int, withSelf bool) {
	t.Helper()
	if !slices.Equal(got.people, people) || got.members != nMembers || got.withSelf != withSelf {
		t.Errorf("%s: %+v, want people %+v, %d members, own avatar %v", what, got, people, nMembers, withSelf)
	}
}

// The channel's own group: one's own avatar before it, then the members
// in their order, then the listeners.
func TestOverviewOfTheChannel(t *testing.T) {
	m := overviewWorld()
	o := m.overview(1, overviewSubtree)
	sameGroup(t, "Lobby", o.direct, append(members(3, 6, 8), listeners(2)...), 3, true)
	if o.hasSub {
		t.Error("an open channel shows a group for its sub-channels")
	}
	if o.direct.count() != 4 || o.direct.listening() != 1 {
		t.Errorf("Lobby counts %d members and %d listeners, want 4 and 1", o.direct.count(), o.direct.listening())
	}
}

// A closed channel also sums up everyone below it, at any depth: members
// first in tree order, then listeners; each person once, a member never
// again as a listener, one listening to several channels once.
func TestOverviewOfAClosedChannel(t *testing.T) {
	m := overviewWorld()
	m.channels[2].expanded = false
	o := m.overview(2, overviewSubtree)
	sameGroup(t, "Games itself", o.direct, append(members(2), listeners(4)...), 1, false)
	if !o.hasSub {
		t.Fatal("a closed channel with sub-channels shows no group for them")
	}
	// cy is in Sub and listens to Deep, fay is in Deep and listens to Sub:
	// both are members only; gus listens to Sub and Deep: once.
	sameGroup(t, "below Games", o.sub, append(members(4, 5, 7), listeners(6, 8)...), 3, false)
}

// One's own avatar comes with the group one is in, also below a closed
// channel; listening oneself counts like anyone listening.
func TestOverviewFindsOneself(t *testing.T) {
	m := overviewWorld()
	m.apply(bus.UserUpdated{User: bus.UserInfo{Session: 1, Name: "me", Channel: 5, Listening: []uint32{2}}})
	m.channels[2].expanded = false
	o := m.overview(2, overviewSubtree)
	sameGroup(t, "Games itself", o.direct, append(members(2), listeners(4, 1)...), 1, false)
	sameGroup(t, "below Games", o.sub, append(members(4, 5, 7), listeners(6, 8)...), 3, true)
	if o.sub.count() != 4 {
		t.Errorf("below Games counts %d members, want 4 with oneself", o.sub.count())
	}
}

// Only the setting that asks for it shows the group below a channel; the
// count shows no groups at all; an open channel and a closed channel
// without sub-channels have no group below them.
func TestOverviewFollowsTheMode(t *testing.T) {
	m := overviewWorld()
	m.channels[2].expanded = false
	if o := m.overview(2, overviewChannel); o.hasSub || len(o.direct.people) != 2 {
		t.Errorf("avatars of the channel only: %+v", o)
	}
	if o := m.overview(2, overviewCount); o.hasSub || len(o.direct.people) != 0 || o.direct.withSelf {
		t.Errorf("count: %+v, want no groups", o)
	}
	m.channels[2].expanded = true
	if o := m.overview(2, overviewSubtree); o.hasSub {
		t.Errorf("open channel with sub-channels: %+v", o)
	}
	m.channels[5].expanded = false
	if o := m.overview(5, overviewSubtree); o.hasSub {
		t.Errorf("closed channel without sub-channels: %+v", o)
	}
	if o := m.overview(99, overviewSubtree); len(o.direct.people) != 0 || o.hasSub {
		t.Errorf("unknown channel: %+v", o)
	}
}

// A group shows at most its limit; the rest is counted. One's own avatar
// takes one of the places and is always shown, never counted in the rest.
func TestOverviewShowsAtMostTheLimit(t *testing.T) {
	g := overviewGroup{people: append(members(1, 2, 3), listeners(4)...), members: 3}
	for _, tc := range []struct{ limit, shown, more int }{{3, 3, 1}, {2, 2, 2}, {5, 4, 0}, {0, 0, 4}} {
		shown, more := g.shown(tc.limit)
		if len(shown) != tc.shown || more != tc.more || !slices.Equal(shown, g.people[:tc.shown]) {
			t.Errorf("limit %d: %d shown, %d more; want %d and %d", tc.limit, len(shown), more, tc.shown, tc.more)
		}
	}
	g.withSelf = true
	for _, tc := range []struct{ limit, shown, more int }{{3, 2, 2}, {1, 0, 4}, {5, 4, 0}, {0, 0, 4}} {
		shown, more := g.shown(tc.limit)
		if len(shown) != tc.shown || more != tc.more || !slices.Equal(shown, g.people[:tc.shown]) {
			t.Errorf("with oneself, limit %d: %d shown besides oneself, %d more; want %d and %d",
				tc.limit, len(shown), more, tc.shown, tc.more)
		}
	}
	if g.size() != 5 {
		t.Errorf("the group has %d people, want 5 with oneself", g.size())
	}
}

// The limits step with the width of the list: 3 and 3 from 298 px, 3 and
// 2 from 287 px, 2 and 2 from 276 px, 2 and 1 from 265 px, 1 and 1 below.
func TestOverviewLimitsFollowTheWidth(t *testing.T) {
	for _, tc := range []struct{ width, direct, sub int }{
		{600, 3, 3}, {298, 3, 3}, {297, 3, 2}, {287, 3, 2}, {286, 2, 2}, {276, 2, 2}, {275, 2, 1}, {265, 2, 1},
		{264, 1, 1}, {220, 1, 1}, {0, 1, 1},
	} {
		if d, s := overviewLimits(tc.width); d != tc.direct || s != tc.sub {
			t.Errorf("width %d: %d and %d, want %d and %d", tc.width, d, s, tc.direct, tc.sub)
		}
	}
}

// With avatars the description says how many users are in the channel,
// whether one is among them and how many listen (or that it is empty);
// the tooltip says the same after the channel's name.
func TestOverviewParts(t *testing.T) {
	for _, c := range []struct {
		name string
		o    channelOverview
		kids bool
		want string
	}{
		{"empty", channelOverview{}, false, "empty"},
		{"only sub-channels", channelOverview{}, true, ""},
		{"one", channelOverview{direct: overviewGroup{people: members(2), members: 1}}, true, "1 user"},
		{"oneself", channelOverview{direct: overviewGroup{withSelf: true}}, true, "1 user, including you"},
		{"with listeners", channelOverview{direct: overviewGroup{people: append(members(2, 3), listeners(4, 5)...),
			members: 2, withSelf: true}}, true, "3 users, including you, 2 listening"},
		{"only a listener", channelOverview{direct: overviewGroup{people: listeners(4)}}, true, "1 listening"},
	} {
		if got := describe(overviewParts(c.o, c.kids), 0); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	o := channelOverview{direct: overviewGroup{people: members(2), members: 1, withSelf: true}}
	if got, want := overviewTip("Lobby", overviewParts(o, true)), "Lobby: 2 users, including you"; got != want {
		t.Errorf("tooltip %q, want %q", got, want)
	}
	if got := overviewTip("Lobby", nil); got != "" {
		t.Errorf("tooltip without anything to say: %q", got)
	}
}

// A closed channel's description adds how many people are in its
// sub-channels or listen to them, oneself counted, how many of them only
// listen, and whether one is among them.
func TestOverviewPartsBelow(t *testing.T) {
	o := channelOverview{direct: overviewGroup{people: members(2), members: 1}, hasSub: true,
		sub: overviewGroup{people: append(members(3, 4), listeners(5)...), members: 2, withSelf: true}}
	if got, want := describe(overviewParts(o, true), 0), "1 user, 4 in sub-channels, 1 of them listening, you are in a sub-channel"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	o.sub = overviewGroup{people: members(3), members: 1}
	if got, want := describe(overviewParts(o, true), 0), "1 user, 1 in a sub-channel"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	o.sub = overviewGroup{people: listeners(3, 4)}
	if got, want := describe(overviewParts(o, true), 0), "1 user, 2 listening in sub-channels"; got != want {
		t.Errorf("only listeners below: %q, want %q", got, want)
	}
	o.hasSub = false
	o.sub = overviewGroup{people: members(3), members: 1}
	if got, want := describe(overviewParts(o, true), 0), "1 user"; got != want {
		t.Errorf("open channel: %q, want %q", got, want)
	}
}
