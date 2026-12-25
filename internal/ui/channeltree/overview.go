package channeltree

// overviewMode is how a channel row sums up who is in it.
type overviewMode int

const (
	// overviewCount shows the number of users and marks one's own channel.
	overviewCount overviewMode = iota
	// overviewChannel shows the avatars of the channel's users and listeners.
	overviewChannel
	// overviewSubtree also shows, for a closed channel, the avatars of
	// everyone in the channels below it.
	overviewSubtree
)

// overviewModeOf reads the channel-users setting ("subtree" for anything
// unknown, as the setting's default).
func overviewModeOf(v string) overviewMode {
	switch v {
	case "count":
		return overviewCount
	case "channel":
		return overviewChannel
	}
	return overviewSubtree
}

// person is one avatar of a channel row's overview.
type person struct {
	session  uint32
	listener bool
}

// overviewGroup is one group of avatars: its people in tree order,
// members before listeners, each person once. One's own avatar is not
// among them: withSelf shows it first in the group.
type overviewGroup struct {
	people   []person
	members  int // the first members of people are members, the rest listeners
	withSelf bool
}

// count is the number of members, oneself included.
func (g overviewGroup) count() int {
	if g.withSelf {
		return g.members + 1
	}
	return g.members
}

// listening is the number of listeners.
func (g overviewGroup) listening() int { return len(g.people) - g.members }

// size is the number of people in the group, oneself included.
func (g overviewGroup) size() int { return g.count() + g.listening() }

// shown splits the group's people into those shown and the number of the
// others: at most limit avatars, one's own avatar among them, which is
// always shown.
func (g overviewGroup) shown(limit int) (shown []person, more int) {
	if g.withSelf {
		limit--
	}
	n := max(0, min(limit, len(g.people)))
	return g.people[:n], len(g.people) - n
}

// channelOverview is what a channel row shows of who is in it: the
// channel's own group and, for a closed channel, the group of everyone
// below it (hasSub).
type channelOverview struct {
	direct overviewGroup
	sub    overviewGroup
	hasSub bool
}

// overviewLimits is how many avatars each group shows in a list of the
// given width: fewer in narrower lists, in fixed steps, so that a
// channel's name keeps at least 90 px on the top level with both groups
// and two-digit counts (it gets the list's width less 80 px and the
// stack: 128 px at 3 and 3, 11 px less per avatar fewer).
func overviewLimits(width int) (direct, sub int) {
	switch {
	case width >= 298:
		return 3, 3
	case width >= 287:
		return 3, 2
	case width >= 276:
		return 2, 2
	case width >= 265:
		return 2, 1
	}
	return 1, 1
}

// overview sums up who is in channel id for its row.
func (m *treeModel) overview(id uint32, mode overviewMode) channelOverview {
	var o channelOverview
	n, ok := m.channels[id]
	if !ok || mode == overviewCount {
		return o
	}
	g := newGroupBuilder(m)
	g.addMembers(n.users)
	g.addListeners(n.listeners)
	o.direct = g.group()
	if mode != overviewSubtree || m.isOpen(id) || len(n.children) == 0 {
		return o
	}
	o.hasSub = true
	sub := newGroupBuilder(m)
	var listeners []uint32
	var rec func(id uint32, depth int)
	rec = func(id uint32, depth int) {
		c, ok := m.channels[id]
		if !ok || depth > 64 { // guards against a parent cycle
			return
		}
		sub.addMembers(c.users)
		listeners = append(listeners, c.listeners...)
		for _, k := range c.children {
			rec(k, depth+1)
		}
	}
	for _, k := range n.children {
		rec(k, 1)
	}
	sub.addListeners(listeners)
	o.sub = sub.group()
	return o
}

// groupBuilder collects one group: members first, then listeners who are
// not members, each person once.
type groupBuilder struct {
	m         *treeModel
	seen      map[uint32]bool
	members   []person
	listeners []person
	withSelf  bool
}

func newGroupBuilder(m *treeModel) *groupBuilder {
	return &groupBuilder{m: m, seen: map[uint32]bool{}}
}

func (g *groupBuilder) addMembers(sessions []uint32) {
	for _, s := range sessions { // a user is a member of one channel only
		g.seen[s] = true
		if s == g.m.self && g.m.hasSelf() {
			g.withSelf = true
			continue
		}
		g.members = append(g.members, person{session: s})
	}
}

// addListeners adds the listeners after all members are known.
func (g *groupBuilder) addListeners(sessions []uint32) {
	for _, s := range sessions {
		if g.seen[s] {
			continue
		}
		g.seen[s] = true
		g.listeners = append(g.listeners, person{session: s, listener: true})
	}
}

func (g *groupBuilder) group() overviewGroup {
	return overviewGroup{
		people:   append(g.members, g.listeners...),
		members:  len(g.members),
		withSelf: g.withSelf,
	}
}
