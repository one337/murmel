package channeltree

import (
	"strings"
	"testing"

	"github.com/one337/murmel/internal/bus"
)

// One may not enter a channel its own rules keep one out of, and none below
// it, unless the server lets one in there. The channel one is in is open.
func TestNoEntry(t *testing.T) {
	m := newTreeModel()
	chs := lockedAbove() // Den (4) and Nook (5) below Quiet (3), which is closed
	chs[4].EnterDenied = true
	open := ch(6, 3, "Terrace", 0) // says nothing about its own rules
	other := ch(7, 0, "Attic", 0)
	other.EnterDenied = true // left from when a channel above was closed
	m.apply(bus.Connected{SelfSession: 1, Channels: append(chs, open, other), Users: []bus.UserInfo{{Session: 1, Name: "me", Channel: 1}}})
	check := func(when string, want ...uint32) {
		t.Helper()
		closed := map[uint32]bool{}
		for _, id := range want {
			closed[id] = true
		}
		for id := range uint32(9) { // 8 does not exist
			if got := m.noEntry(id); got != closed[id] {
				t.Errorf("%s: channel %d closed: %v", when, id, got)
			}
		}
	}
	check("elsewhere", 3, 4)
	m.apply(bus.UserUpdated{User: bus.UserInfo{Session: 1, Name: "me", Channel: 3}, Changed: bus.UserChangeChannel})
	check("in it", 4)
	quiet := m.channels[3].info
	quiet.PasswordNeeded = false
	m.apply(bus.ChannelUpdated{Channel: quiet, Changed: bus.ChannelChangeEnter})
	check("once it is open")
}

// A lock in the row of a channel one may not enter, and of the closed ones
// below it, says so to the pointer and to screen readers. It follows the
// server, and goes when one enters.
func TestGTKLockWhereOneMayNotEnter(t *testing.T) {
	needGTK(t)
	for _, mode := range []overviewMode{overviewCount, overviewSubtree} {
		tree, b, _, _ := focusTree(t, 5, 10)
		var closed, self = bus.ChannelInfo{}, bus.UserInfo{}
		onMain(func() {
			tree.setOverview(mode)
			closed, self = tree.model.channels[4].info, tree.model.users[tree.model.self]
		})
		below := ch(50, 4, "Below", 0)
		below.EnterDenied = true
		b.Emit(bus.ChannelAdded{Channel: below})
		onMain(func() { tree.setExpanded(4, true) })
		waitFor(t, "the row below", func() bool { return tree.channelRows[50] != nil })
		shows := func(when string, want map[uint32]bool) {
			t.Helper()
			waitFor(t, when, func() bool {
				for id, r := range tree.channelRows {
					if r.lock.Visible() != want[id] || strings.HasPrefix(r.text.desc, "no entry") != want[id] {
						return false
					}
				}
				return true
			})
		}
		shows("no lock", nil)
		closed.PasswordNeeded, closed.EnterDenied = true, true
		b.Emit(bus.ChannelUpdated{Channel: closed, Changed: bus.ChannelChangeEnter})
		shows("the locks", map[uint32]bool{4: true, 50: true})
		onMain(func() {
			tree.setExpanded(4, false)
			tree.setExpanded(4, true) // new rows
		})
		shows("the locks of new rows", map[uint32]bool{4: true, 50: true})
		self.Channel = 4
		b.Emit(bus.UserUpdated{User: self, Changed: bus.UserChangeChannel})
		shows("the lock below one's own channel", map[uint32]bool{50: true})
		closed.PasswordNeeded = false
		b.Emit(bus.ChannelUpdated{Channel: closed, Changed: bus.ChannelChangeEnter})
		shows("no lock again", nil)
	}
}
