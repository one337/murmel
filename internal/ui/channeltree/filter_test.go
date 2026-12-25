package channeltree

import (
	"testing"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
)

func TestFilterConditions(t *testing.T) {
	m := searchModel()
	m.channels[2].expanded = true
	set := func(id uint32, f func(*bus.ChannelInfo)) { f(&m.channels[id].info) }
	perm := func(p gumble.Permission) *int { n := int(p); return &n }
	set(1, func(c *bus.ChannelInfo) { c.MaxUsers = 2 }) // full, one's own
	set(2, func(c *bus.ChannelInfo) { c.MaxUsers = 4; c.Permissions = perm(gumble.PermissionEnter) })
	set(3, func(c *bus.ChannelInfo) { c.EnterDenied = true; c.PasswordNeeded = true })
	set(4, func(c *bus.ChannelInfo) { c.Permissions = perm(gumble.PermissionSpeak) })
	m.apply(bus.UserUpdated{User: bus.UserInfo{Session: 1, Name: "Me", Channel: 1, Listening: []uint32{4}}})
	more := func(n int) condition { return condition{moreThan, n, people} }
	for what, c := range map[string]struct {
		f    filter
		want []uint32
	}{
		"nobody":              {filter{conditions: []condition{{lessThan, 1, people}}}, []uint32{0, 1}},
		"exactly two":         {filter{conditions: []condition{{exactly, 2, people}}}, []uint32{1}},
		"somebody":            {filter{conditions: []condition{more(0)}}, []uint32{1, 2, 3, 4}},
		"two conditions":      {filter{conditions: []condition{more(0), {lessThan, 1, people}}}, []uint32{1}},
		"more than 2 free":    {filter{conditions: []condition{{moreThan, 2, freePlaces}}}, []uint32{0, 1, 2, 3, 4}},
		"more than 3 free":    {filter{conditions: []condition{{moreThan, 3, freePlaces}}}, []uint32{0, 1, 3, 4}},
		"enter":               {filter{enter: true}, []uint32{0, 1, 2}},
		"speak":               {filter{speak: true}, []uint32{0, 1, 3, 4}},
		"password":            {filter{password: true}, []uint32{1, 3}},
		"listening":           {filter{listening: true}, []uint32{1, 4}},
		"enter and listening": {filter{enter: true, listening: true}, []uint32{1}},
	} {
		m.setFilter(c.f)
		for id := range uint32(5) {
			want := false
			for _, w := range c.want {
				want = want || w == id
			}
			if got := m.passes(id); got != want {
				t.Errorf("%s: channel %d passes %v", what, id, got)
			}
		}
	}
}

// filterModel is searchModel with an empty channel Archive in Games, which
// is closed, and an empty channel Hall with Stage inside.
func filterModel() *treeModel {
	m := searchModel()
	for _, c := range []bus.ChannelInfo{{ID: 5, ParentID: 2, Name: "Archive", Position: 5}, {ID: 6, Name: "Hall", Position: 6}, {ID: 7, ParentID: 6, Name: "Stage"}} {
		m.apply(bus.ChannelAdded{Channel: c})
	}
	m.apply(bus.UserAdded{User: bus.UserInfo{Session: 7, Name: "Nora", Channel: 7}})
	return m
}

func TestFilterKeepsWhatIsOpen(t *testing.T) {
	m := filterModel()
	before := shown(m)
	check := func(what, want string) {
		t.Helper()
		if got := shown(m); got != want {
			t.Errorf("%s:\n got %s\nwant %s", what, got, want)
		}
	}
	f := filter{conditions: []condition{{moreThan, 0, people}}}
	m.setFilter(f)
	check("somebody", "-(Root), -Lobby, Biscuit, Me, +Games, -Quiet, Sir Purrabelle, -(Hall), -Stage, Nora")
	m.setOpen(2, true)
	m.setOpen(6, false)
	check("opened and closed", "-(Root), -Lobby, Biscuit, Me, -Games, Rasputin, -Raid Team, ear Biscuit, Catzilla, -Quiet, Sir Purrabelle, +(Hall)")
	f.inside = true
	m.setFilter(f)
	check("with everything inside", "-(Root), -Lobby, Biscuit, Me, -Games, Rasputin, -Raid Team, ear Biscuit, Catzilla, -(Archive), -Quiet, Sir Purrabelle, +(Hall)")
	m.setFilter(filter{})
	m.setOpen(2, false)
	m.setOpen(6, true)
	check("without", before)
}

func TestFilterAndSearch(t *testing.T) {
	m := filterModel()
	m.setFilter(filter{conditions: []condition{{lessThan, 1, people}}})
	check := func(text, want string, without int) {
		t.Helper()
		m.setSearch(text)
		if got := shown(m); got != want || m.foundWithout() != without {
			t.Errorf("%s:\n got %s (%d without the filter)\nwant %s (%d)", text, got, m.foundWithout(), want, without)
		}
	}
	check("ra", "", 4)                      // only people and channels with people
	check("me", "-(Root), -(Lobby), Me", 2) // one's own channel, if it fits
	check("a", "-(Root), -(Games), +Archive, +Hall", 9)
}
