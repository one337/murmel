package channeltree

import (
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/bus"
)

const (
	// The server answers for one channel at a time: a few are asked for at
	// once, the ones in the list first.
	askAtOnce     = 20
	askIntervalMs = 100
	// askPause is the least time between two rounds. The server takes back
	// all permissions whenever something changes, on a large server often.
	askPause = 10 * time.Second
)

// permissionRound asks for the permissions in all channels while the
// filter needs them.
type permissionRound struct {
	left    []uint32
	running bool
	again   bool // a round waits for the pause to end
	last    time.Time
}

// askForFilter starts a round when the filter needs permissions that are
// unknown; until the answer comes, a channel stays in the list.
func (t *Tree) askForFilter() {
	r := &t.round
	if !t.model.filter.speak || r.running || r.again || !t.model.hasSelf() {
		return
	}
	left := t.unknownPermissions()
	if len(left) == 0 {
		return
	}
	if wait := askPause - time.Since(r.last); !r.last.IsZero() && wait > 0 {
		r.again = true
		glib.TimeoutAdd(uint(wait.Milliseconds())+1, func() bool { //nolint:gosec // at most askPause
			r.again = false
			t.askForFilter()
			return false
		})
		return
	}
	r.left, r.running, r.last = left, true, time.Now()
	if t.askNext() {
		glib.TimeoutAdd(askIntervalMs, t.askNext)
	}
}

// askNext asks for the next few; false when the round is over.
func (t *Tree) askNext() bool {
	r := &t.round
	if !t.model.filter.speak {
		r.left = nil
	}
	n := min(askAtOnce, len(r.left))
	for _, id := range r.left[:n] {
		if _, known := t.model.channelPerm(id); t.model.has(rowID{id: id}) && !known {
			t.b.Emit(bus.ChannelPermissionRequested{ChannelRef: t.model.channelRef(id)})
		}
	}
	r.left = r.left[n:]
	r.running = len(r.left) > 0
	return r.running
}

// unknownPermissions lists the channels whose permissions are unknown, the
// ones in the list first.
func (t *Tree) unknownPermissions() []uint32 {
	inList := map[uint32]bool{}
	for _, id := range t.listOrder() {
		inList[id.id] = inList[id.id] || !id.user
	}
	var shown, hidden []uint32
	for _, id := range t.model.channelOrder() {
		if _, known := t.model.channelPerm(id); known {
			continue
		}
		if inList[id] {
			shown = append(shown, id)
		} else {
			hidden = append(hidden, id)
		}
	}
	return append(shown, hidden...)
}
