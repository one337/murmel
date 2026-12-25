package channeltree

import (
	"cmp"
	"slices"
	"sort"
	"strings"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
)

// channelNode is one channel with its ordered child channels, users and
// listeners (users who listen to it without being in it).
type channelNode struct {
	info      bus.ChannelInfo
	children  []uint32
	users     []uint32
	listeners []uint32
	expanded  bool
}

// entryKind discriminates flat-walk entries.
type entryKind uint8

const (
	entryChannel entryKind = iota
	entryUser
	entryListener
)

// entry is one row position in the flattened visible tree: a channel (id
// is its ID), a user or a listener (id is the session; channel is the
// channel listened to).
type entry struct {
	kind    entryKind
	id      uint32
	depth   int
	channel uint32
}

// treeModel is the widget's ordered view over the bus world state. It is
// maintained incrementally from bus events (never rebuilt from a full
// snapshot except on connect/disconnect) and walked to produce the flat row
// order for the wide list. Pure data - no GTK - so the ordering and
// incremental-apply logic is unit-testable without a display.
type treeModel struct {
	channels map[uint32]*channelNode
	users    map[uint32]bus.UserInfo
	self     uint32
	speaking map[uint32]bool
	root     uint32
	hasRoot  bool
	// listeners: the server lets users listen in on channels.
	listeners bool
	search    search
	filter    filter
}

func newTreeModel() *treeModel {
	return &treeModel{
		channels: map[uint32]*channelNode{},
		users:    map[uint32]bus.UserInfo{},
		speaking: map[uint32]bool{},
	}
}

// channelRef and userRef mean what the tree shows under a number.
func (m *treeModel) channelRef(id uint32) bus.ChannelRef {
	if n, ok := m.channels[id]; ok {
		return n.info.Ref()
	}
	return bus.ChannelRef{ChannelID: id}
}

func (m *treeModel) userRef(session uint32) bus.UserRef {
	if u, ok := m.users[session]; ok {
		return u.Ref()
	}
	return bus.UserRef{Session: session}
}

func (m *treeModel) reset() {
	m.search = search{}
	m.channels = map[uint32]*channelNode{}
	m.users = map[uint32]bus.UserInfo{}
	m.self = 0
	m.speaking = map[uint32]bool{}
	m.root = 0
	m.hasRoot = false
	m.listeners = false
}

// apply folds one bus event into the model, mirroring the bus store's
// semantics but keeping child/user ordering. Returns true when the change
// requires structural row work (insert/remove/move) rather than an in-place
// row update.
func (m *treeModel) apply(ev bus.Event) bool {
	if _, voice := ev.(bus.VoiceActivity); !voice {
		m.search.found = nil
	}
	switch e := ev.(type) {
	case bus.Connected:
		m.reset()
		m.self = e.SelfSession
		m.listeners = e.ChannelListeners
		for _, ch := range e.Channels {
			m.addChannel(ch)
		}
		for _, u := range e.Users {
			m.addUser(u)
		}
		return true
	case bus.Disconnected:
		m.reset()
		return true
	case bus.ChannelAdded:
		return m.addChannel(e.Channel)
	case bus.ChannelRemoved:
		if _, ok := m.channels[e.ID]; !ok {
			return false
		}
		parent := m.parentOf(e.ID)
		m.detachChannel(e.ID)
		m.removeChannelSubtree(e.ID)
		if !isRoot(e.ID) {
			m.sortChildren(parent)
		}
		// Nobody listens to a channel that is gone (the server ends that
		// first, the client forgets it with the channel).
		for session, u := range m.users {
			kept := slices.DeleteFunc(slices.Clone(u.Listening), func(id uint32) bool {
				_, ok := m.channels[id]
				return !ok
			})
			if len(kept) != len(u.Listening) {
				u.Listening = kept
				m.users[session] = u
			}
		}
		return true
	case bus.ChannelUpdated:
		node, ok := m.channels[e.Channel.ID]
		if !ok {
			return m.addChannel(e.Channel)
		}
		old := node.info.ParentID
		if old != e.Channel.ParentID {
			// Taken from its old parent before info names the new one.
			m.detachChannel(e.Channel.ID)
			node.info = e.Channel
			m.attachChannel(e.Channel.ID)
			m.sortChildren(old)
			m.sortChildren(e.Channel.ParentID)
			return true
		}
		node.info = e.Channel
		if e.Changed.Has(bus.ChannelChangePosition) || e.Changed.Has(bus.ChannelChangeName) {
			if !isRoot(e.Channel.ID) {
				m.sortChildren(e.Channel.ParentID)
				return true
			}
		}
		return false
	case bus.UserAdded:
		return m.addUser(e.User)
	case bus.UserRemoved:
		if _, ok := m.users[e.Session]; !ok {
			return false
		}
		delete(m.users, e.Session)
		delete(m.speaking, e.Session)
		for _, n := range m.channels {
			removeOrdered(&n.users, e.Session)
			removeOrdered(&n.listeners, e.Session)
		}
		return true
	case bus.UserUpdated:
		old, ok := m.users[e.User.Session]
		if !ok {
			return m.addUser(e.User)
		}
		m.users[e.User.Session] = e.User
		structural := false
		if !slices.Equal(old.Listening, e.User.Listening) {
			for _, id := range old.Listening {
				if n, ok := m.channels[id]; ok {
					removeOrdered(&n.listeners, e.User.Session)
				}
			}
			m.addListening(e.User)
			structural = true
		}
		if old.Channel != e.User.Channel {
			for _, n := range m.channels {
				removeOrdered(&n.users, e.User.Session)
			}
			if n, ok := m.channels[e.User.Channel]; ok {
				insertOrdered(&n.users, e.User.Session, m.lessUser)
			}
			structural = true
		}
		return structural
	case bus.VoiceActivity:
		if _, ok := m.users[e.Session]; !ok {
			return false
		}
		m.speaking[e.Session] = e.Active
		return false
	}
	return false
}

// isRoot reports whether id is the server's root channel. Mumble's root
// channel always has ID 0; its direct children also carry ParentID 0
// (bus.ChannelInfo has no "no parent" marker), so the parent field alone
// cannot identify the root.
func isRoot(id uint32) bool { return id == 0 }

func (m *treeModel) addChannel(ch bus.ChannelInfo) bool {
	if _, ok := m.channels[ch.ID]; ok {
		return false
	}
	m.channels[ch.ID] = &channelNode{info: ch, expanded: true}
	if isRoot(ch.ID) {
		m.root = ch.ID
		m.hasRoot = true
	}
	// Channels and users that arrived before this channel (parent IDs can
	// be higher than child IDs after moves) hang off it now.
	for id, n := range m.channels {
		if id != ch.ID && !isRoot(id) && n.info.ParentID == ch.ID {
			m.attachChannel(id)
		}
	}
	m.sortChildren(ch.ID)
	for session, u := range m.users {
		if u.Channel == ch.ID {
			insertOrdered(&m.channels[ch.ID].users, session, m.lessUser)
		}
		if slices.Contains(u.Listening, ch.ID) {
			insertOrdered(&m.channels[ch.ID].listeners, session, m.lessUser)
		}
	}
	if isRoot(ch.ID) {
		return true
	}
	if _, ok := m.channels[ch.ParentID]; !ok {
		// Parent not seen yet: attached when it arrives (see above).
		return false
	}
	m.attachChannel(ch.ID)
	m.sortChildren(ch.ParentID)
	return true
}

func (m *treeModel) attachChannel(id uint32) {
	ch := m.channels[id]
	if isRoot(id) {
		return
	}
	if p, ok := m.channels[ch.info.ParentID]; ok && !containsOrdered(p.children, id) {
		p.children = append(p.children, id)
	}
}

func (m *treeModel) detachChannel(id uint32) {
	if isRoot(id) {
		return
	}
	if p, ok := m.channels[m.channels[id].info.ParentID]; ok {
		removeOrdered(&p.children, id)
	}
}

// removeChannelSubtree drops a channel and everything below it.
func (m *treeModel) removeChannelSubtree(id uint32) {
	n, ok := m.channels[id]
	if !ok {
		return
	}
	for _, c := range n.children {
		m.removeChannelSubtree(c)
	}
	delete(m.channels, id)
}

func (m *treeModel) addUser(u bus.UserInfo) bool {
	if _, ok := m.users[u.Session]; ok {
		return false
	}
	m.users[u.Session] = u
	shown := m.addListening(u)
	if n, ok := m.channels[u.Channel]; ok {
		insertOrdered(&n.users, u.Session, m.lessUser)
		return true
	}
	return shown
}

// addListening lists u as a listener in each known channel u listens to;
// it reports whether there was one.
func (m *treeModel) addListening(u bus.UserInfo) bool {
	added := false
	for _, id := range u.Listening {
		if n, ok := m.channels[id]; ok && !containsOrdered(n.listeners, u.Session) {
			insertOrdered(&n.listeners, u.Session, m.lessUser)
			added = true
		}
	}
	return added
}

func (m *treeModel) parentOf(id uint32) uint32 {
	if n, ok := m.channels[id]; ok {
		return n.info.ParentID
	}
	return 0
}

func (m *treeModel) sortChildren(parent uint32) {
	p, ok := m.channels[parent]
	if !ok {
		return
	}
	slices.SortStableFunc(p.children, m.compareChannel)
}

func (m *treeModel) compareChannel(a, b uint32) int {
	ca, cb := m.channels[a].info, m.channels[b].info
	return cmp.Or(
		cmp.Compare(ca.Position, cb.Position),
		strings.Compare(ca.Name, cb.Name),
		cmp.Compare(ca.ID, cb.ID),
	)
}

func (m *treeModel) lessUser(a, b uint32) bool {
	ua, ub := m.users[a], m.users[b]
	if ua.Name != ub.Name {
		return ua.Name < ub.Name
	}
	return ua.Session < ub.Session
}

// isListening reports whether the model shows session as a listener in
// channel.
func (m *treeModel) isListening(session, channel uint32) bool {
	n, ok := m.channels[channel]
	return ok && containsOrdered(n.listeners, session)
}

// hasSelf reports whether the local user is known (connected and synced).
func (m *treeModel) hasSelf() bool {
	_, ok := m.users[m.self]
	return ok
}

// openTo opens channel id and every channel above it, also in what a search
// shows.
func (m *treeModel) openTo(id uint32) {
	target := id
	for range 64 { // guards against a parent cycle
		n, ok := m.channels[id]
		if !ok {
			return
		}
		n.expanded = true
		if m.searching() && id == target {
			m.setOpen(id, true)
		} else {
			delete(m.search.open, id) // open with something found inside
		}
		if isRoot(id) {
			return
		}
		id = n.info.ParentID
	}
}

// openAbove opens the channels that row id is in, at any depth.
func (m *treeModel) openAbove(id rowID) {
	switch {
	case id.listener:
		m.openTo(id.channel)
	case id.user:
		m.openTo(m.users[id.id].Channel)
	case !isRoot(id.id):
		m.openTo(m.parentOf(id.id))
	}
}

// selfChannel returns the local user's channel (0 while unknown).
func (m *treeModel) selfChannel() uint32 {
	if u, ok := m.users[m.self]; ok {
		return u.Channel
	}
	return 0
}

// selfBelow returns the row that stands for one's own channel while that
// channel is hidden in a closed channel: the first closed channel on the
// way down from Root to it (ok false if one's own channel shows itself or
// is unknown).
func (m *treeModel) selfBelow() (uint32, bool) {
	if !m.hasSelf() {
		return 0, false
	}
	// The channels above one's own, nearest first; the bound guards
	// against a parent cycle.
	var up []uint32
	for id := m.selfChannel(); !isRoot(id) && len(up) < 64; {
		n, ok := m.channels[id]
		if !ok {
			return 0, false
		}
		id = n.info.ParentID
		up = append(up, id)
	}
	for i := len(up) - 1; i >= 0; i-- {
		if _, ok := m.channels[up[i]]; ok && !m.isOpen(up[i]) {
			return up[i], true
		}
	}
	return 0, false
}

// walk flattens the visible (expanded) tree depth-first: each channel, then
// (if expanded) its listeners, its users and its sub-channels. A filter
// leaves the channels that pass and those above them. A search leaves the
// channels and people found in them and the channels above, and everything
// in a channel found that one opened.
func (m *treeModel) walk() []entry {
	var out []entry
	f := m.found()
	// inside: in a channel whose content is shown.
	var rec func(id uint32, depth int, inside bool)
	rec = func(id uint32, depth int, inside bool) {
		inside = inside && (m.filter.inside || m.passes(id))
		n, ok := m.channels[id]
		if !ok || !inside && !f.channels[id] && !f.above[id] {
			return
		}
		out = append(out, entry{kind: entryChannel, id: id, depth: depth})
		if !m.isOpen(id) {
			return // a collapsed channel hides its users and sub-channels
		}
		inside = inside || f.channels[id] && (!m.searching() || m.search.open[id])
		if inside {
			for _, s := range n.listeners {
				out = append(out, entry{kind: entryListener, id: s, channel: id, depth: depth + 1})
			}
		}
		for _, s := range n.users {
			if inside || f.users[s] {
				out = append(out, entry{kind: entryUser, id: s, depth: depth + 1})
			}
		}
		for _, c := range n.children {
			rec(c, depth+1, inside)
		}
	}
	if m.hasRoot {
		rec(m.root, 0, !m.narrowed())
	}
	return out
}

// walkAll is walk with every channel open and nothing left out.
func (m *treeModel) walkAll() []entry {
	var out []entry
	var rec func(id uint32, depth int)
	rec = func(id uint32, depth int) {
		n, ok := m.channels[id]
		if !ok || depth > 64 { // guards against a parent cycle
			return
		}
		out = append(out, entry{kind: entryChannel, id: id, depth: depth})
		for _, s := range n.listeners {
			out = append(out, entry{kind: entryListener, id: s, channel: id, depth: depth + 1})
		}
		for _, s := range n.users {
			out = append(out, entry{kind: entryUser, id: s, depth: depth + 1})
		}
		for _, c := range n.children {
			rec(c, depth+1)
		}
	}
	if m.hasRoot {
		rec(m.root, 0)
	}
	return out
}

// below lists the entries walk shows inside channel id: its users and
// sub-channels, as far as they are open. Empty if id is closed.
func (m *treeModel) below(id uint32) []entry {
	walk := m.walk()
	for i, e := range walk {
		if e.kind != entryChannel || e.id != id {
			continue
		}
		end := i + 1
		for end < len(walk) && walk[end].depth > e.depth {
			end++
		}
		return walk[i+1 : end]
	}
	return nil
}

// channelOrder lists all channels depth-first, as the tree shows them
// when everything is expanded.
func (m *treeModel) channelOrder() []uint32 {
	var out []uint32
	var rec func(id uint32, depth int)
	rec = func(id uint32, depth int) {
		n, ok := m.channels[id]
		if !ok || depth > 64 { // guards against a parent cycle
			return
		}
		out = append(out, id)
		for _, c := range n.children {
			rec(c, depth+1)
		}
	}
	if m.hasRoot {
		rec(m.root, 0)
	}
	return out
}

// channelStep returns the channel delta places from the local user's in
// channelOrder, skipping channels known to deny Enter (unknown ones count
// as enterable: the server decides); false at either end.
func channelStep(m *treeModel, delta int) (uint32, bool) {
	order := m.channelOrder()
	here := -1
	for i, id := range order {
		if id == m.selfChannel() {
			here = i
		}
	}
	if here < 0 || delta == 0 {
		return 0, false
	}
	step := 1
	if delta < 0 {
		step = -1
	}
	for i := here + step; i >= 0 && i < len(order); i += step {
		id := order[i]
		if p, known := m.channelPerm(id); known && !p.Has(gumble.PermissionEnter) {
			continue
		}
		return id, true
	}
	return 0, false
}

func insertOrdered(list *[]uint32, id uint32, less func(a, b uint32) bool) {
	i := sort.Search(len(*list), func(i int) bool { return less(id, (*list)[i]) })
	*list = append(*list, 0)
	copy((*list)[i+1:], (*list)[i:])
	(*list)[i] = id
}

func removeOrdered(list *[]uint32, id uint32) {
	for i, v := range *list {
		if v == id {
			*list = append((*list)[:i:i], (*list)[i+1:]...)
			return
		}
	}
}

func containsOrdered(list []uint32, id uint32) bool {
	return slices.Contains(list, id)
}
