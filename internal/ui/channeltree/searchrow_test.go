package channeltree

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/clicktest"
)

// searchTree shows the channels and people of searchModel, everything
// open.
func searchTree(t *testing.T) (*Tree, *bus.Bus) {
	t.Helper()
	m := searchModel()
	ev := bus.Connected{SelfSession: 1}
	for id := range uint32(5) {
		ev.Channels = append(ev.Channels, m.channels[id].info)
	}
	for s := uint32(1); s <= 5; s++ {
		ev.Users = append(ev.Users, m.users[s])
	}
	return bigTree(t, ev)
}

// bigTree shows a connection in a window.
func bigTree(t *testing.T, ev bus.Connected) (*Tree, *bus.Bus) {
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
	b.Emit(ev)
	waitFor(t, "the tree to be built", func() bool { return len(tree.userRows) == len(ev.Users) })
	return tree, b
}

// typed puts text into the search field and waits until the list shows
// what it finds.
func typed(t *testing.T, tree *Tree, text string) {
	t.Helper()
	onMain(func() {
		tree.FocusSearch()
		tree.search.entry.SetText(text)
	})
	waitFor(t, "the search for "+text, func() bool { return tree.model.search.text == fold(text) })
}

func rows(tree *Tree) []rowID {
	var ids []rowID
	onMain(func() { ids = tree.listOrder() })
	return ids
}

func hasClass(tree *Tree, class string) []rowID {
	var out []rowID
	onMain(func() {
		for _, id := range tree.listOrder() {
			if tree.rowFor(id).HasCSSClass(class) {
				out = append(out, id)
			}
		}
	})
	return out
}

func TestGTKSearchInTheChannelList(t *testing.T) {
	needGTK(t)
	tree, b := searchTree(t)
	targets, joins := record[bus.ChatTargetChanged](t, b), record[bus.ChannelJoinRequested](t, b)
	all := rows(tree)
	person := func(s uint32) rowID { return rowID{user: true, id: s} }

	typed(t, tree, "ra")
	if got, want := rows(tree), []rowID{{id: 0}, {id: 2}, person(3), {id: 3}, {id: 4}, person(5)}; !slices.Equal(got, want) {
		t.Fatalf("rows %v, want %v", got, want)
	}
	onMain(func() {
		for id, want := range map[uint32]bool{0: true, 2: true, 3: false, 4: true} {
			if got := tree.channelRows[id].name.HasCSSClass("dimmed"); got != want {
				t.Errorf("channel %d dimmed %v", id, got)
			}
		}
		if a := tree.userRows[3].name.Attributes(); a == nil || a.String() != "0 2 weight heavy\n2 4294967295 weight normal" {
			t.Errorf("Rasputin is written with %v", a)
		}
		if a := tree.channelRows[2].name.Attributes(); a == nil || a.String() != "0 4294967295 weight normal" {
			t.Error("Games has something found in it")
		}
	})
	if got := hasClass(tree, "found-first"); !slices.Equal(got, []rowID{person(3)}) {
		t.Errorf("marked %v", got)
	}

	// Enter chooses the first, as Enter in the list does.
	onMain(func() { tree.search.entry.Emit("activate") })
	if got := targets(1)[0].Session; got != 3 {
		t.Errorf("conversation with %d", got)
	}
	// Down goes on from there into the list.
	onMain(func() { tree.focusFound() })
	if id, _ := focused(tree); id != (rowID{id: 3}) {
		t.Errorf("the focus is on %v", id)
	}
	if got := hasClass(tree, "found-first"); len(got) != 0 {
		t.Errorf("still marked: %v", got)
	}

	// A channel is chosen by joining it; letters still waiting count.
	onMain(func() {
		tree.search.entry.SetText("quiet")
		tree.search.entry.Emit("activate")
	})
	if got := joins(1)[0].ChannelID; got != 4 {
		t.Errorf("joined %d", got)
	}

	// Escape clears the field first and hides it then.
	onMain(func() { tree.search.entry.Emit("stop-search") })
	if got := rows(tree); !slices.Equal(got, all) {
		t.Errorf("after the search %v, want %v", got, all)
	}
	onMain(func() {
		if !tree.search.row.Visible() {
			t.Error("the field is gone")
		}
		tree.search.entry.Emit("stop-search")
		if tree.search.row.Visible() {
			t.Error("the field is still there")
		}
	})
	if _, ok := focused(tree); !ok {
		t.Error("the focus is not in the list")
	}
}

// Hidden, the search field has no effect, and is empty when it comes back.
func TestGTKHiddenSearchHasNoEffect(t *testing.T) {
	needGTK(t)
	tree, _ := searchTree(t)
	var told []bool
	onMain(func() { tree.OnSearchShown(func(on bool) { told = append(told, on) }) })
	all := rows(tree)
	typed(t, tree, "ra")
	onMain(func() { tree.ShowSearch(false) })
	if got := rows(tree); !slices.Equal(got, all) {
		t.Errorf("rows %v, want %v", got, all)
	}
	onMain(func() {
		tree.FocusSearch()
		if got := tree.search.entry.Text(); got != "" {
			t.Errorf("the field has %q", got)
		}
		if !slices.Equal(told, []bool{true, false, true}) {
			t.Errorf("told %v", told)
		}
	})
}

// What changes about people and channels during a search leaves the part
// found in bold.
func TestGTKSearchKeepsTheFoundPartBold(t *testing.T) {
	needGTK(t)
	tree, b := searchTree(t)
	typed(t, tree, "ra")
	bold := func() (out []string) {
		onMain(func() {
			for _, id := range tree.listOrder() {
				label := (*gtk.Label)(nil)
				if id.user {
					label = tree.userRows[id.id].name
				} else {
					label = tree.channelRows[id.id].name
				}
				if a := label.Layout().Attributes(); a != nil && strings.Contains(a.String(), "weight heavy") {
					out = append(out, label.Text())
				}
			}
		})
		return out
	}
	want := bold()
	if len(want) != 3 {
		t.Fatalf("bold: %v", want)
	}
	var people []bus.UserInfo
	onMain(func() {
		for _, u := range tree.model.users {
			people = append(people, u)
		}
	})
	for _, u := range people {
		u.SelfMuted = !u.SelfMuted
		b.Emit(bus.UserUpdated{User: u})
	}
	for _, id := range []uint32{2, 3, 4} {
		var c bus.ChannelInfo
		onMain(func() { c = tree.model.channels[id].info })
		c.MaxUsers = 9
		b.Emit(bus.ChannelUpdated{Channel: c})
	}
	waitFor(t, "the change", func() bool { return tree.model.channels[4].info.MaxUsers == 9 && !tree.rebuildPending })
	if got := bold(); !slices.Equal(got, want) {
		t.Errorf("bold: %v, want %v", got, want)
	}
	for _, u := range people {
		if u.Session == 3 {
			u.Name, u.SelfMuted = "Rabbit", false
			b.Emit(bus.UserUpdated{User: u})
		}
	}
	b.Emit(bus.ChannelUpdated{Channel: bus.ChannelInfo{ID: 3, ParentID: 2, Name: "Our Raid Team"}})
	waitFor(t, "the new names", func() bool {
		return tree.channelRows[3].name.Text() == "Our Raid Team" && tree.userRows[3].name.Text() == "Rabbit" && !tree.rebuildPending
	})
	b.Emit(bus.VoiceActivity{Session: 3, Active: true})
	waitFor(t, "the voice", func() bool { return tree.userRows[3].icons[iconSpeaking].Visible() })
	onMain(func() {
		for name, want := range map[*gtk.Label]string{tree.channelRows[3].name: "0 4 weight normal\n4 6 weight heavy\n6 4294967295 weight normal", tree.userRows[3].name: "0 2 weight heavy\n2 4294967295 weight normal"} {
			if a := name.Attributes(); a == nil || a.String() != want {
				t.Errorf("%s: %v, want %s", name.Text(), a, want)
			}
		}
	})
	typed(t, tree, "rab")
	onMain(func() {
		if a := tree.userRows[3].name.Attributes(); a.String() != "0 3 weight heavy\n3 4294967295 weight normal" {
			t.Errorf("found while speaking: %v", a)
		}
	})
}

// Ctrl+F during a search selects its text, so typing starts a new one.
func TestGTKSearchAgainReplacesTheText(t *testing.T) {
	needGTK(t)
	tree, _ := searchTree(t)
	typed(t, tree, "ra")
	onMain(func() { tree.list.Root().Cast().(*gtk.Window).Present() })
	waitFor(t, "the input focus", func() bool { return tree.list.Root().Cast().(*gtk.Window).IsActive() })
	focusRow(t, tree, rows(tree)[0])
	onMain(func() { tree.FocusSearch() })
	if err := clicktest.Press(clicktest.KeyA); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a new search", func() bool { return tree.search.entry.Text() == "a" })
}

func TestGTKSearchFindsNothing(t *testing.T) {
	needGTK(t)
	tree, b := searchTree(t)
	typed(t, tree, "<zz")
	onMain(func() {
		if !tree.search.none.Visible() || tree.root.Visible() {
			t.Error("the list is shown")
		}
		if got := tree.search.none.Description(); got != "No channel and no person matches “&lt;zz”." {
			t.Error(got)
		}
	})
	b.Emit(bus.UserAdded{User: bus.UserInfo{Session: 9, Name: "Q<ZZ", Channel: 1}})
	waitFor(t, "someone who fits", func() bool { return tree.root.Visible() && !tree.search.none.Visible() })
}

// The outcome follows what happens, but no row goes while its menu is
// open.
func TestGTKSearchWaitsForAnOpenMenu(t *testing.T) {
	needGTK(t)
	tree, b := searchTree(t)
	typed(t, tree, "ra")
	onMain(func() { tree.userMenu(3, gdk.NewRectangle(0, 0, 1, 1), false) })
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 3, Name: "Rasputin", Channel: 1}})
	b.Emit(bus.UserRemoved{Session: 5})
	time.Sleep(3 * rebuildInterval)
	if got := rows(tree); len(got) != 6 {
		t.Errorf("rows while the menu is open: %v", got)
	}
	onMain(func() { tree.menu.popover.Popdown() })
	want := []rowID{{id: 0}, {id: 1}, {user: true, id: 3}, {id: 2}, {id: 3}}
	waitFor(t, "the list to follow", func() bool { return slices.Equal(tree.listOrder(), want) })
}

// Letters typed in the list start a search, other keys do not.
func TestWhichKeysStartASearch(t *testing.T) {
	for _, k := range []struct {
		key  uint
		mods gdk.ModifierType
		want bool
	}{
		{gdk.KEY_a, 0, true}, {gdk.KEY_R, gdk.ShiftMask, true}, {gdk.KEY_5, 0, true}, {gdk.KEY_udiaeresis, 0, true}, {gdk.KEY_dead_acute, 0, true},
		{gdk.KEY_a, gdk.ControlMask, false}, {gdk.KEY_a, gdk.AltMask, false}, {gdk.KEY_space, 0, false},
		{gdk.KEY_F5, 0, false}, {gdk.KEY_Delete, 0, false}, {gdk.KEY_Tab, 0, false}, {gdk.KEY_Shift_L, 0, false},
	} {
		if got := startsSearch(k.key, k.mods); got != k.want {
			t.Errorf("key %x with %v: %v", k.key, k.mods, got)
		}
	}
}

func TestGTKTypingInTheListSearches(t *testing.T) {
	needGTK(t)
	tree, _ := searchTree(t)
	press := func(keys ...byte) {
		t.Helper()
		if err := clicktest.Press(keys...); err != nil {
			t.Fatal(err)
		}
	}
	focusRow(t, tree, rowID{id: 1})
	onMain(func() { tree.list.Root().Cast().(*gtk.Window).Present() })
	waitFor(t, "the input focus", func() bool {
		return tree.rowFor(rowID{id: 1}).HasFocus() && tree.list.Root().Cast().(*gtk.Window).IsActive()
	})
	press(clicktest.KeyR, clicktest.KeyA)
	waitFor(t, "the search", func() bool { return tree.model.search.text == "ra" && tree.search.entry.Text() == "ra" })
	press(clicktest.KeyDown)
	waitFor(t, "the row after the first found", func() bool { return tree.rowFor(rowID{id: 3}).HasFocus() })
	press(clicktest.KeyR)
	waitFor(t, "the letter after the others", func() bool { return tree.search.entry.Text() == "rar" })
	press(clicktest.KeyEscape)
	waitFor(t, "the end of the search", func() bool { return !tree.model.searching() && tree.search.row.Visible() })
	press(clicktest.KeyEscape)
	waitFor(t, "the list", func() bool { return !tree.search.row.Visible() && tree.focusInTree() != nil })
}

// activeTree is searchTree in a window that gets the keys.
func activeTree(t *testing.T) (*Tree, *bus.Bus) {
	t.Helper()
	tree, b := searchTree(t)
	onMain(func() { tree.list.Root().Cast().(*gtk.Window).Present() })
	waitFor(t, "the input focus", func() bool { return tree.list.Root().Cast().(*gtk.Window).IsActive() })
	return tree, b
}

func pressReal(t *testing.T, keys ...byte) {
	t.Helper()
	if err := clicktest.Press(keys...); err != nil {
		t.Fatal(err)
	}
}

// inView reports whether the whole row is on screen; main loop only.
func inView(tree *Tree, id rowID) bool {
	row := tree.rowFor(id)
	if row == nil || tree.anchor != nil || tree.rebuildPending {
		return false
	}
	r, ok := row.ComputeBounds(tree.root)
	return ok && r.Height() > 0 && r.Y() >= 0 && r.Y()+r.Height() <= float32(tree.root.Height())
}

// A channel entered from the search is open then, and so are those above
// it, during the search and after it.
func TestGTKChannelEnteredFromTheSearchIsOpen(t *testing.T) {
	needGTK(t)
	tree, b := activeTree(t)
	joins := record[bus.ChannelJoinRequested](t, b)
	onMain(func() { tree.setExpanded(3, false); tree.setExpanded(2, false) })
	typed(t, tree, "raid")
	pressReal(t, clicktest.KeyReturn)
	if got := joins(1)[0].ChannelID; got != 3 {
		t.Fatalf("joined %d", got)
	}
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 1, Name: "Me", Channel: 3}})
	me := rowID{user: true, id: 1}
	open := func(when string) {
		t.Helper()
		waitFor(t, "the channel to be open "+when, func() bool { return tree.model.isOpen(2) && tree.model.isOpen(3) && inView(tree, me) })
		onMain(func() {
			if !tree.hasTarget || tree.target != (rowID{id: 3}) {
				t.Errorf("%s: %v is selected", when, tree.target)
			}
		})
	}
	open("during the search")
	pressReal(t, clicktest.KeyEscape, clicktest.KeyEscape)
	waitFor(t, "the end of the search", func() bool { return !tree.search.row.Visible() })
	open("after it")
}

// Enter on the channel one is in ends the search, from the search field and
// from the list, and shows the channel open; on another channel the search
// stays.
func TestGTKEnterOnOnesOwnChannelEndsTheSearch(t *testing.T) {
	needGTK(t)
	for _, c := range []struct {
		name, text string
		keys       []byte
		ends       bool
	}{
		{"from the field", "raid", []byte{clicktest.KeyReturn}, true},
		{"in the list", "ra", []byte{clicktest.KeyDown, clicktest.KeyReturn}, true},
		{"another channel", "quiet", []byte{clicktest.KeyReturn}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			tree, b := activeTree(t)
			b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 1, Name: "Me", Channel: 3}})
			waitFor(t, "the move", func() bool { return tree.model.selfChannel() == 3 && !tree.rebuildPending })
			focusRow(t, tree, rowID{user: true, id: 5}) // had the focus last
			onMain(func() { tree.setExpanded(3, false); tree.setExpanded(2, false) })
			typed(t, tree, c.text)
			if c.name == "in the list" {
				waitFor(t, "the first row found", func() bool { return tree.search.first == rowID{user: true, id: 3} })
			}
			pressReal(t, c.keys...)
			own := rowID{id: 3}
			if !c.ends {
				waitFor(t, "the choice", func() bool { return tree.hasTarget && tree.target == rowID{id: 4} })
				onMain(func() {
					if !tree.search.row.Visible() {
						t.Error("the search ended")
					}
				})
				return
			}
			waitFor(t, "the end of the search", func() bool { return !tree.search.row.Visible() && inView(tree, own) })
			onMain(func() {
				if !tree.model.isOpen(2) || !tree.model.isOpen(3) || tree.rowFor(rowID{user: true, id: 1}) == nil {
					t.Errorf("open: %v and %v", tree.model.isOpen(2), tree.model.isOpen(3))
				}
				if id, ok := tree.focusedID(); !ok || id != own {
					t.Errorf("the focus is on %+v (%v)", id, ok)
				}
			})
			checkMarked(t, tree, own, "after Enter")
		})
	}
}

// Escape in the list ends the search in one step; the row keeps the focus
// and shows in the tree, also when the channels above it were closed.
func TestGTKEscapeInTheListEndsTheSearch(t *testing.T) {
	needGTK(t)
	for _, c := range []struct {
		name, text string
		downs      int
		want       rowID
	}{
		{"person", "ra", 0, rowID{user: true, id: 3}},
		{"channel", "ra", 1, rowID{id: 3}},
		{"no text", "", 0, rowID{id: 2}},
	} {
		t.Run(c.name, func(t *testing.T) {
			tree, _ := activeTree(t)
			onMain(func() { tree.setExpanded(3, false); tree.setExpanded(2, c.text == "") })
			if c.text == "" {
				onMain(tree.FocusSearch)
			} else {
				typed(t, tree, c.text)
			}
			focusRow(t, tree, c.want)
			pressReal(t, clicktest.KeyEscape)
			waitFor(t, "the end of the search", func() bool { return !tree.search.row.Visible() && !tree.model.searching() })
			waitFor(t, "the row in view", func() bool { return inView(tree, c.want) })
			if got, ok := focused(tree); !ok || got != c.want {
				t.Errorf("the focus is on %v, want %v", got, c.want)
			}
			onMain(func() {
				if tree.search.entry.Text() != "" {
					t.Error("the field is not empty")
				}
			})
		})
	}
}

// Escape first ends what is going on in the list.
func TestGTKEscapeLeavesTheSearchToAMenuOrAMove(t *testing.T) {
	needGTK(t)
	tree, _ := activeTree(t)
	typed(t, tree, "me")
	focusRow(t, tree, rowID{user: true, id: 1})
	still := func(when string) {
		t.Helper()
		onMain(func() {
			if !tree.search.row.Visible() || tree.model.search.text != "me" {
				t.Errorf("%s: the search has ended", when)
			}
		})
	}
	pressReal(t, clicktest.KeyMenu)
	waitFor(t, "the menu", func() bool { return tree.menu != nil && tree.menu.popover.Mapped() })
	pressReal(t, clicktest.KeyEscape)
	waitFor(t, "the menu to close", func() bool { return tree.menu == nil && tree.rowFor(rowID{user: true, id: 1}).HasFocus() })
	still("after the menu")

	onMain(func() { tree.startMove(tree.model.userRef(1)) })
	waitFor(t, "the move", func() bool { return tree.moving != nil && tree.focusInTree() != nil })
	pressReal(t, clicktest.KeyEscape)
	waitFor(t, "the end of the move", func() bool { return tree.moving == nil })
	still("after the move")

	onMain(func() {
		tree.handlePressed = true
		if tree.onKey(gdk.KEY_Escape, 0, 0) {
			t.Error("taken while a handle is pressed")
		}
		tree.handlePressed, tree.drag = false, &treeDrag{}
		if tree.onKey(gdk.KEY_Escape, 0, 0) {
			t.Error("taken during a drag")
		}
		tree.drag = nil
	})
	still("after a drag")
	waitFor(t, "the focus in the list", func() bool { return tree.focusInTree() != nil && tree.list.Root().Cast().(*gtk.Window).IsActive() })
	pressReal(t, clicktest.KeyEscape)
	waitFor(t, "the end of the search", func() bool { return !tree.search.row.Visible() })
	onMain(func() {
		if tree.onKey(gdk.KEY_Escape, 0, 0) {
			t.Error("taken without a search")
		}
	})
}

// The row that has the focus comes back into view, too, if it was scrolled
// away.
func TestGTKEscapeInTheListScrollsToTheRow(t *testing.T) {
	needGTK(t)
	ev := bus.Connected{SelfSession: 1, Channels: []bus.ChannelInfo{{ID: 0, Name: "Root"}}, Users: []bus.UserInfo{{Session: 1, Name: "Me"}}}
	for id := uint32(1); id <= 60; id++ {
		ev.Channels = append(ev.Channels, bus.ChannelInfo{ID: id, Name: fmt.Sprintf("Room %d", id), Position: int32(id)})
	}
	tree, _ := bigTree(t, ev)
	last := rowID{id: 60}
	onMain(func() { tree.list.Root().Cast().(*gtk.Window).Present() })
	waitFor(t, "the input focus", func() bool { return tree.list.Root().Cast().(*gtk.Window).IsActive() })
	typed(t, tree, "room")
	waitFor(t, "the rows", func() bool {
		return tree.rowFor(last) != nil && tree.rowFor(last).Width() > 0 && tree.anchor == nil && !tree.rebuildPending
	})
	focusRow(t, tree, last)
	waitFor(t, "the top", func() bool {
		adj := tree.root.VAdjustment()
		if adj.Value() != 0 {
			adj.SetValue(0)
			return false
		}
		return tree.rowFor(last).HasFocus() && !inView(tree, last)
	})
	pressReal(t, clicktest.KeyEscape)
	waitFor(t, "the last row again", func() bool { return !tree.search.row.Visible() && inView(tree, last) })
}

// One's own channel opens, too, when the one above it was closed during the
// search.
func TestSearchOpensToOnesOwnChannel(t *testing.T) {
	m := searchModel()
	m.setSearch("raid")
	m.setOpen(2, false)
	m.openTo(3)
	if !m.isOpen(2) || !m.isOpen(3) {
		t.Errorf("open: %v and %v", m.isOpen(2), m.isOpen(3))
	}
	m.setSearch("")
	if !m.isOpen(2) || !m.isOpen(3) {
		t.Errorf("after the search: %v and %v", m.isOpen(2), m.isOpen(3))
	}
}

// inList counts the rows in the list and those of them one can see.
func inList(tree *Tree) (all, visible int) {
	onMain(func() {
		for c := tree.list.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			if _, ok := gtk.BaseWidget(c).Cast().(*gtk.ListBoxRow); !ok {
				continue // shown when the list is empty
			}
			all++
			if gtk.BaseWidget(c).Visible() {
				visible++
			}
		}
	})
	return all, visible
}

// The rows that are not found stay in the list out of sight, in its order,
// and go when the search row does.
func TestGTKSearchKeepsHiddenRowsApart(t *testing.T) {
	needGTK(t)
	tree, b := searchTree(t)
	onMain(func() { tree.setExpanded(2, false) })
	before := rows(tree)
	if all, visible := inList(tree); all != len(before) || visible != all {
		t.Errorf("%d rows, %d visible, want %d", all, visible, len(before))
	}
	onMain(func() { tree.FocusSearch() })
	total := 0
	onMain(func() { total = len(tree.model.walkAll()) })
	waitFor(t, "all rows to be built", func() bool { return !tree.parked.building })
	if all, visible := inList(tree); all != total || visible != len(before) {
		t.Errorf("%d rows, %d visible, want %d and %d", all, visible, total, len(before))
	}
	inOrder := func(when string) {
		t.Helper()
		onMain(func() {
			var want []rowID
			for _, e := range tree.model.walkAll() {
				want = append(want, e.rowID())
			}
			if got := tree.allRows(); !slices.Equal(got, want) {
				t.Errorf("%s: rows %v, want %v", when, got, want)
			}
		})
	}
	inOrder("built")

	typed(t, tree, "ra")
	// Someone out of sight goes to another channel, a new one comes.
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 1, Name: "Me", Channel: 4}})
	b.Emit(bus.UserAdded{User: bus.UserInfo{Session: 9, Name: "Zed", Channel: 1}})
	waitFor(t, "the rows to follow", func() bool {
		return tree.model.users[1].Channel == 4 && !tree.rebuildPending && !tree.parked.building && tree.parkedRow(rowID{user: true, id: 9}) != nil
	})
	inOrder("moved")
	// Another name is found at once.
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 9, Name: "Ezra", Channel: 1}})
	waitFor(t, "the new name", func() bool { return tree.rowFor(rowID{user: true, id: 9}) != nil })
	b.Emit(bus.UserRemoved{Session: 9})
	waitFor(t, "the row to go", func() bool { return len(tree.allRows()) == total })

	onMain(func() { tree.ShowSearch(false) })
	if all, visible := inList(tree); all != visible || all != len(rows(tree)) {
		t.Errorf("after the search %d rows, %d visible, want %d", all, visible, len(rows(tree)))
	}
	onMain(func() {
		if n := len(tree.parked.channels) + len(tree.parked.users) + len(tree.parked.listeners); n != 0 {
			t.Errorf("%d rows kept", n)
		}
	})
}

// The arrow keys pass over the rows out of sight.
func TestGTKSearchArrowKeysPassHiddenRows(t *testing.T) {
	needGTK(t)
	tree, _ := searchTree(t)
	onMain(func() { tree.FocusSearch() })
	waitFor(t, "all rows to be built", func() bool { return !tree.parked.building })
	typed(t, tree, "ra")
	order := rows(tree)
	focusRow(t, tree, order[0])
	onMain(func() { tree.list.Root().Cast().(*gtk.Window).Present() })
	waitFor(t, "the input focus", func() bool {
		return tree.rowFor(order[0]).HasFocus() && tree.list.Root().Cast().(*gtk.Window).IsActive()
	})
	for _, id := range order[1:] {
		if err := clicktest.Press(clicktest.KeyDown); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the next visible row", func() bool { return tree.rowFor(id).HasFocus() })
	}
}

// What is typed while rows are still being built is searched for as soon as
// they are; Enter does not wait.
func TestGTKSearchWaitsForItsRows(t *testing.T) {
	needGTK(t)
	for _, enter := range []bool{false, true} {
		tree, _ := searchTree(t)
		onMain(func() {
			tree.setExpanded(2, false)
			tree.FocusSearch()
			if !tree.parked.building {
				t.Error("nothing to build")
			}
			tree.search.entry.SetSearchDelay(60_000) // only what follows counts
			tree.search.entry.SetText("ra")
			tree.search.entry.Emit("search-changed")
			if tree.model.searching() {
				t.Error("does not wait")
			}
			if enter {
				tree.search.entry.Emit("activate")
				if !tree.model.searching() {
					t.Error("Enter waits")
				}
			}
		})
		waitFor(t, "the search", func() bool { return tree.model.search.text == "ra" && !tree.parked.building && !tree.search.waiting })
	}
}
