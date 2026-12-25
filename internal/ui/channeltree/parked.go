package channeltree

import (
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// parkedRows are rows in the list that are not visible. While the search
// row is shown, the list has the rows of all channels and people, also of
// those not found or in closed channels: showing and hiding hundreds of
// rows is fast, building or inserting them would hold up the typing.
// Everything else only knows the visible rows.
type parkedRows struct {
	channels  map[uint32]*channelRowWidgets
	users     map[uint32]*userRowWidgets
	listeners map[listenerKey]*listenerRowWidgets
	// building: the missing rows are being built, a few at a time.
	building bool
}

func newParkedRows() parkedRows {
	return parkedRows{channels: map[uint32]*channelRowWidgets{}, users: map[uint32]*userRowWidgets{}, listeners: map[listenerKey]*listenerRowWidgets{}}
}

// parking reports whether rows that are not to be seen stay in the list.
func (t *Tree) parking() bool { return t.search.row.Visible() }

// listEntries is what the list has rows for, or will have, in its order.
func (t *Tree) listEntries() []entry {
	if t.parking() {
		return t.model.walkAll()
	}
	return t.model.walk()
}

// parkedRow is the row of id if it is parked, else nil.
func (t *Tree) parkedRow(id rowID) *gtk.ListBoxRow {
	switch {
	case id.listener:
		if r, ok := t.parked.listeners[listenerKey{id.id, id.channel}]; ok {
			return r.root
		}
	case id.user:
		if r, ok := t.parked.users[id.id]; ok {
			return r.root
		}
	default:
		if r, ok := t.parked.channels[id.id]; ok {
			return r.root
		}
	}
	return nil
}

// park hides a row.
func (t *Tree) park(id rowID) {
	row := t.rowFor(id)
	switch {
	case id.listener:
		k := listenerKey{id.id, id.channel}
		t.parked.listeners[k] = t.listenerRows[k]
		delete(t.listenerRows, k)
	case id.user:
		t.parked.users[id.id] = t.userRows[id.id]
		delete(t.userRows, id.id)
	default:
		t.parked.channels[id.id] = t.channelRows[id.id]
		delete(t.channelRows, id.id)
	}
	row.SetVisible(false)
}

// unpark shows a parked row again. The caller refreshes it.
func (t *Tree) unpark(id rowID) {
	row := t.parkedRow(id)
	switch {
	case id.listener:
		k := listenerKey{id.id, id.channel}
		r := t.parked.listeners[k]
		delete(t.parked.listeners, k)
		t.listenerRows[k] = r
		r.setVolume(t.listenVolumeOf(id.channel))
	case id.user:
		r := t.parked.users[id.id]
		delete(t.parked.users, id.id)
		t.userRows[id.id] = r
		r.setLocalAudio(t.localAudioOf(id.id))
	default:
		t.channelRows[id.id] = t.parked.channels[id.id]
		delete(t.parked.channels, id.id)
	}
	showTarget(row, t.hasTarget && t.target == id)
	row.SetVisible(true)
}

// allRows lists the rows in the list, the parked ones too, in its order.
func (t *Tree) allRows() []rowID {
	ids := t.rowIdentities()
	for id, r := range t.parked.channels {
		ids[coreglib.BaseObject(r.root).Native()] = rowID{id: id}
	}
	for session, r := range t.parked.users {
		ids[coreglib.BaseObject(r.root).Native()] = rowID{user: true, id: session}
	}
	for k, r := range t.parked.listeners {
		ids[coreglib.BaseObject(r.root).Native()] = listenerRowID(k.session, k.channel)
	}
	return t.inListOrder(ids)
}

const (
	buildStep  = 8 * time.Millisecond // at a time
	buildCheck = 4                    // rows between two looks at the clock
)

// buildAhead builds the rows a search may show, a few at a time while
// nothing else is to be done.
func (t *Tree) buildAhead() {
	if t.parked.building || !t.parking() {
		return
	}
	t.parked.building = true
	glib.IdleAdd(func() bool {
		// With a rebuild pending the list has another order; the rebuild
		// starts this again.
		t.parked.building = t.parking() && !t.rebuildPending && t.buildSome()
		if !t.parked.building && t.search.waiting && !t.rebuildPending {
			t.searchFor(t.search.entry.Text())
		}
		return t.parked.building
	})
}

// buildSome builds some of the missing rows; false when there are none left.
func (t *Tree) buildSome() bool {
	start, built := time.Now(), 0
	for i, e := range t.model.walkAll() {
		id := e.rowID()
		if t.rowFor(id) != nil || t.parkedRow(id) != nil {
			continue
		}
		if built%buildCheck == 0 && built > 0 && time.Since(start) > buildStep {
			return true
		}
		// All rows before it are there.
		t.list.Insert(t.newRowFor(e), i)
		t.park(id)
		built++
	}
	return false
}

// nextRow is the visible row after row, or before it (nil: none).
func nextRow(row gtk.Widgetter, before bool) gtk.Widgetter {
	for {
		if before {
			row = gtk.BaseWidget(row).PrevSibling()
		} else {
			row = gtk.BaseWidget(row).NextSibling()
		}
		if row == nil || gtk.BaseWidget(row).Visible() {
			return row
		}
	}
}
