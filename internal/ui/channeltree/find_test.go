package channeltree

import (
	"slices"
	"strings"
	"testing"

	"github.com/one337/murmel/internal/bus"
)

func TestMatchIgnoresCaseAndAccents(t *testing.T) {
	for _, c := range []struct{ name, typed, found string }{
		{"Raid Team", "ra", "Ra"},
		{"Sir Purrabelle", "RA", "ra"},
		{"Café Noir", "cafe", "Café"},
		{"Cafe\u0301 Noir", "café n", "Cafe\u0301 N"},
		{"Straße 5", "strasse", "Straße"},
		{"Übungsraum", "ubung", "Übung"},
		{"ŁÓDŹ", "ód", "ÓD"},
		{"a🎉b", "🎉", "🎉"},
		{"Lobby", "x", ""},
		{"Lobby", "", ""},
	} {
		from, to := match(c.name, fold(c.typed))
		got := ""
		if from >= 0 {
			got = c.name[from:to]
		}
		if got != c.found {
			t.Errorf("%q in %q: found %q, want %q", c.typed, c.name, got, c.found)
		}
	}
}

// searchModel is Root > Lobby (self, Biscuit), Games > (Rasputin), Raid
// Team (Catzilla), Quiet (Sir Purrabelle), with Games closed.
func searchModel() *treeModel {
	m := newTreeModel()
	ch := func(id, parent uint32, name string) bus.ChannelInfo {
		return bus.ChannelInfo{ID: id, ParentID: parent, Name: name, Position: int32(id)}
	}
	m.apply(bus.Connected{SelfSession: 1,
		Channels: []bus.ChannelInfo{ch(0, 0, "Root"), ch(1, 0, "Lobby"), ch(2, 0, "Games"), ch(3, 2, "Raid Team"), ch(4, 0, "Quiet")},
		Users: []bus.UserInfo{{Session: 1, Name: "Me", Channel: 1}, {Session: 2, Name: "Biscuit", Channel: 1, Listening: []uint32{3}},
			{Session: 3, Name: "Rasputin", Channel: 2}, {Session: 4, Name: "Catzilla", Channel: 3}, {Session: 5, Name: "Sir Purrabelle", Channel: 4}}})
	m.channels[2].expanded = false
	return m
}

// shown lists the model's rows: dimmed channels in brackets, open ones
// with a "-", closed ones with a "+".
func shown(m *treeModel) string {
	var out []string
	for _, e := range m.walk() {
		if e.kind != entryChannel {
			name := m.users[e.id].Name
			if e.kind == entryListener {
				name = "ear " + name
			}
			out = append(out, name)
			continue
		}
		name := m.channels[e.id].info.Name
		if m.dimmed(e.id) {
			name = "(" + name + ")"
		}
		out = append(out, map[bool]string{true: "-", false: "+"}[m.isOpen(e.id)]+name)
	}
	return strings.Join(out, ", ")
}

func TestSearchShowsWhatIsFoundAndTheChannelsAbove(t *testing.T) {
	m := searchModel()
	before := shown(m)
	check := func(what, want string) {
		t.Helper()
		if got := shown(m); got != want {
			t.Errorf("%s:\n got %s\nwant %s", what, got, want)
		}
	}
	m.setSearch(" RA ")
	check("ra", "-(Root), -(Games), Rasputin, +Raid Team, -(Quiet), Sir Purrabelle")
	if n := m.found().hits(); n != 3 {
		t.Errorf("%d hits, want 3", n)
	}
	m.setOpen(3, true)
	check("a channel found is opened", "-(Root), -(Games), Rasputin, -Raid Team, ear Biscuit, Catzilla, -(Quiet), Sir Purrabelle")
	m.setOpen(2, false)
	check("a channel above is closed", "-(Root), +(Games), -(Quiet), Sir Purrabelle")
	m.apply(bus.UserAdded{User: bus.UserInfo{Session: 6, Name: "Rainer", Channel: 1}})
	check("someone comes", "-(Root), -(Lobby), Rainer, +(Games), -(Quiet), Sir Purrabelle")
	m.apply(bus.UserRemoved{Session: 5})
	m.apply(bus.UserRemoved{Session: 6})
	check("they leave", "-(Root), +(Games)")
	m.setSearch("zzz")
	check("nothing found", "")
	m.apply(bus.UserAdded{User: bus.UserInfo{Session: 5, Name: "Sir Purrabelle", Channel: 4}})
	m.setSearch("")
	check("after the search", before)
}

func TestSearchFindsTheRootChannel(t *testing.T) {
	m := searchModel()
	m.setSearch("root")
	if got := shown(m); got != "+Root" {
		t.Error(got)
	}
}

func TestSearchEndsWithTheConnection(t *testing.T) {
	m := searchModel()
	m.setSearch("ra")
	m.apply(bus.Disconnected{})
	if m.searching() || !slices.Equal(m.walk(), nil) {
		t.Error("still searching")
	}
}
