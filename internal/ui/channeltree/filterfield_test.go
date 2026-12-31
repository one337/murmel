package channeltree

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/ui/atspitest"
	"github.com/one337/murmel/internal/ui/clicktest"
)

// filterTree shows filterModel with the filter open.
func filterTree(t *testing.T) (*Tree, *bus.Bus) {
	t.Helper()
	m := filterModel()
	ev := bus.Connected{SelfSession: 1}
	for id := range uint32(8) {
		ev.Channels = append(ev.Channels, m.channels[id].info)
	}
	for _, s := range []uint32{1, 2, 3, 4, 5, 7} {
		ev.Users = append(ev.Users, m.users[s])
	}
	tree, b := bigTree(t, ev)
	onMain(func() { tree.list.Root().Cast().(*gtk.Window).Present() })
	waitFor(t, "the window", func() bool { return tree.list.Root().Cast().(*gtk.Window).IsActive() })
	onMain(tree.ToggleFilter)
	waitFor(t, "the filter", func() bool { return tree.search.filter.button.Popover().Mapped() })
	return tree, b
}

func tagTexts(tree *Tree) (out []string) {
	for c := tree.search.filter.tags.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		out = append(out, gtk.BaseWidget(c).Cast().(*gtk.Button).Child().(*gtk.Box).FirstChild().(*gtk.Label).Text())
	}
	return out
}

func pressed(t *testing.T, keys ...byte) {
	t.Helper()
	if err := clicktest.Press(keys...); err != nil {
		t.Fatal(err)
	}
}

func names(tree *Tree) string {
	var out []string
	for _, id := range tree.listOrder() {
		if id.user {
			out = append(out, tree.model.users[id.id].Name)
		} else {
			out = append(out, tree.model.channels[id.id].info.Name)
		}
	}
	return strings.Join(out, ", ")
}

// Opening the filter changes nothing; a new condition is "more than 0
// people" and works at once, as do its fields, the tags and the reset.
func TestGTKFilterConditions(t *testing.T) {
	needGTK(t)
	tree, _ := filterTree(t)
	f := tree.search.filter
	all := rows(tree)
	expect := func(what string, tags []string, want string) {
		t.Helper()
		waitFor(t, what+": "+want, func() bool { return want == "" && len(tree.listOrder()) == len(all) || names(tree) == want })
		onMain(func() {
			if got := tagTexts(tree); !slices.Equal(got, tags) || f.tags.Visible() != (len(tags) > 0) || f.button.HasCSSClass("filter-on") != (len(tags) > 0) {
				t.Errorf("%s: tags %q, shown %v, button marked %v", what, got, f.tags.Visible(), f.button.HasCSSClass("filter-on"))
			}
		})
	}
	expect("opened", nil, "")
	onMain(func() { f.add.Emit("clicked") })
	expect("added", []string{"> 0 people"}, "Root, Lobby, Biscuit, Me, Games, Rasputin, Raid Team, Biscuit, Catzilla, Quiet, Sir Purrabelle, Hall, Stage, Nora")
	onMain(func() {
		if got := f.tags.FirstChild().(*gtk.Button).TooltipText(); got != "Remove filter: more than 0 people" {
			t.Errorf("the tag is read out as %q", got)
		}
	})
	waitFor(t, "the number to have the focus", func() bool {
		return f.rows[0].number.HasFocus() || gtk.BaseWidget(f.rows[0].number.FirstChild()).HasFocus()
	})
	pressed(t, clicktest.KeyUp)
	expect("arrow up", []string{"> 1 person"}, "Root, Lobby, Biscuit, Me")
	pressed(t, clicktest.KeyDown)
	pressed(t, clicktest.KeyDown)
	expect("arrow down, not below 0", []string{"> 0 people"}, "Root, Lobby, Biscuit, Me, Games, Rasputin, Raid Team, Biscuit, Catzilla, Quiet, Sir Purrabelle, Hall, Stage, Nora")
	onMain(func() { f.rows[0].number.SetText("1x") })
	expect("only digits", []string{"> 1 person"}, "Root, Lobby, Biscuit, Me")
	onMain(func() {
		if got := f.rows[0].number.Text(); got != "1" {
			t.Errorf("the field has %q", got)
		}
		f.rows[0].number.SetText("")
	})
	expect("an empty field changes nothing", []string{"> 1 person"}, "Root, Lobby, Biscuit, Me")
	onMain(func() { f.rows[0].fields[0].SetSelected(uint(lessThan)) })
	expect("fewer than", []string{"< 1 person"}, "Root, Lobby, Biscuit, Me, Games, Archive, Hall")
	onMain(func() {
		f.rows[0].fields[1].SetSelected(uint(freePlaces))
		f.checks[0].SetActive(true)
	})
	expect("two parts", []string{"< 1 free place", "Can be entered"}, "")
	onMain(func() { f.tags.FirstChild().(*gtk.Button).Emit("clicked") })
	expect("without the first", []string{"Can be entered"}, "")
	onMain(func() {
		if len(f.rows) != 0 {
			t.Errorf("%d conditions left", len(f.rows))
		}
		f.reset.Emit("clicked")
		if f.checks[0].Active() || f.reset.Sensitive() {
			t.Error("not reset")
		}
	})
	expect("reset", nil, "")
}

// The fields of all conditions stand in line, and the number shows three
// digits.
func TestGTKFilterFieldsAreInLine(t *testing.T) {
	needGTK(t)
	tree, _ := filterTree(t)
	f := tree.search.filter
	onMain(func() {
		f.set(filter{conditions: []condition{{moreThan, 888, people}, {lessThan, 5, freePlaces}, {exactly, 88, people}}})
	})
	waitFor(t, "the fields", func() bool { return len(f.rows) == 3 && f.rows[2].number.Width() > 0 && f.rows[2].number.Mapped() })
	onMain(func() {
		var want string
		for i, r := range f.rows {
			got := ""
			for _, w := range []*gtk.Widget{&r.fields[0].Widget, &r.number.Widget, &r.fields[1].Widget} {
				b, _ := w.ComputeBounds(f.list)
				got += fmt.Sprintf("%v+%v ", b.X(), b.Width())
			}
			if want == "" {
				want = got
			}
			if got != want {
				t.Errorf("condition %d at %s, the first at %s", i, got, want)
			}
		}
		text := f.rows[0].number.FirstChild().(*gtk.Text)
		w, _ := text.CreatePangoLayout("888").PixelSize()
		if text.Width() < w {
			t.Errorf("three digits need %d px, there are %d", w, text.Width())
		}
	})
}

// Hidden, the row has no effect; shown again, the filter is back and the
// search empty.
func TestGTKHiddenFilterHasNoEffect(t *testing.T) {
	needGTK(t)
	tree, _ := filterTree(t)
	all := rows(tree)
	onMain(func() { tree.search.filter.set(filter{conditions: []condition{{moreThan, 1, people}}}) })
	some := rows(tree)
	if len(some) >= len(all) {
		t.Fatalf("%d rows", len(some))
	}
	onMain(func() { tree.ShowSearch(false) })
	if got := rows(tree); !slices.Equal(got, all) {
		t.Errorf("hidden: %v, want %v", got, all)
	}
	onMain(func() { tree.ShowSearch(true) })
	if got := rows(tree); !slices.Equal(got, some) {
		t.Errorf("shown: %v, want %v", got, some)
	}
}

// With the filter in the way of all results, the page says how many there
// are, and its button resets the filter only.
func TestGTKFilterHidesAllResults(t *testing.T) {
	needGTK(t)
	tree, _ := filterTree(t)
	onMain(func() { tree.search.filter.set(filter{conditions: []condition{{moreThan, 5, people}}}) })
	typed(t, tree, "ra")
	waitFor(t, "the page", func() bool { return tree.search.none.Visible() })
	onMain(func() {
		if got := tree.search.none.Description(); got != "Without the filter there are 4 results." || !tree.search.reset.Visible() {
			t.Errorf("%q, button %v", got, tree.search.reset.Visible())
		}
		tree.search.reset.Emit("clicked")
		if tree.search.none.Visible() || tree.model.search.text != "ra" || tree.model.filter.active() {
			t.Error("the filter still holds")
		}
	})
}

// The filter for speaking asks for permissions only when it is switched
// on, a few at a time, and again after the server took them back.
func TestGTKFilterAsksForPermissions(t *testing.T) {
	needGTK(t)
	tree, b := filterTree(t)
	asked := record[bus.ChannelPermissionRequested](t, b)
	onMain(func() { tree.search.filter.checks[0].SetActive(true) })
	if got := asked(1); len(got) != 0 {
		t.Errorf("asked for %v before", got)
	}
	// What is in the list comes first; Raid Team and Archive are in the
	// closed Games.
	onMain(func() { tree.setExpanded(2, false) })
	onMain(func() { tree.search.filter.checks[1].SetActive(true) })
	first := asked(8)
	if n := len(first); n == 8 && (first[6].ChannelID != 3 || first[7].ChannelID != 5) {
		t.Errorf("order %v", first)
	}
	got := map[uint32]bool{}
	for _, e := range asked(8) {
		got[e.ChannelID] = true
	}
	if len(got) != 8 {
		t.Errorf("asked for %v", got)
	}
	no, yes := int(gumble.PermissionEnter), int(gumble.PermissionSpeak|gumble.PermissionEnter)
	for id := range uint32(8) {
		p := &no
		if id == 3 {
			p = &yes
		}
		info := filterModel().channels[id].info
		info.Permissions = p
		b.Emit(bus.ChannelUpdated{Channel: info})
	}
	waitFor(t, "the channels one may speak in", func() bool { return names(tree) == "Root, Lobby, Biscuit, Me, Games" })
	onMain(func() { tree.setExpanded(2, true) })
	waitFor(t, "the channel inside", func() bool { return names(tree) == "Root, Lobby, Biscuit, Me, Games, Raid Team, Biscuit, Catzilla" })
	// Taken back, they are asked for again, but not at once.
	b.Emit(bus.ChannelUpdated{Channel: filterModel().channels[3].info})
	if got := asked(9); len(got) != 8 {
		t.Errorf("asked again at once: %v", got[8:])
	}
	onMain(func() {
		if !tree.round.again {
			t.Error("no other round waits")
		}
	})
}

// The filter stays inside the window: in a low one the conditions scroll,
// the last check button stays below them, and the fields keep their line.
// With room again nothing scrolls.
func TestGTKFilterStaysInTheWindow(t *testing.T) {
	needGTK(t)
	tree, _ := filterTree(t)
	f := tree.search.filter
	win := tree.list.Root().Cast().(*gtk.Window)
	pop := f.button.Popover()
	three := filter{conditions: []condition{{moreThan, 5, people}, {lessThan, 5, freePlaces}, {exactly, 8, people}}}
	inside := func() bool {
		at, _ := f.button.ComputePoint(win, graphene.NewPointAlloc().Init(0, 0))
		b, ok := gtk.BaseWidget(pop.FirstChild()).ComputeBounds(pop)
		dx, dy := pop.SurfaceTransform()
		wx, wy := win.SurfaceTransform()
		popup := &gdk.Popup{Surface: *gdk.BaseSurface(pop.Surface())}
		left := float32(popup.PositionX()) + float32(dx-wx) + b.X()
		top := float32(popup.PositionY()) + float32(dy-wy) + b.Y()
		return ok && pop.Mapped() && left >= 0 && top >= at.Y() && left+b.Width() <= float32(win.Width()) && top+b.Height() <= float32(win.Height())
	}
	scrolls := func() bool { a := f.scroll.VAdjustment(); return a.Upper() > a.PageSize() }
	oneLine := func() bool {
		first, _ := f.rows[0].fields[0].ComputeBounds(f.list)
		last, _ := f.rows[0].fields[1].ComputeBounds(f.list)
		return first.Y() == last.Y()
	}
	onMain(func() { win.SetDefaultSize(360, 660) })
	waitFor(t, "the opened filter", func() bool { return win.Width() == 360 && win.Height() == 660 && !scrolls() && inside() })
	onMain(func() { f.set(three) })
	waitFor(t, "three conditions", func() bool { return !scrolls() && oneLine() && inside() })
	onMain(func() { win.SetDefaultSize(360, 330) })
	waitFor(t, "the low window", func() bool { return win.Height() == 330 && scrolls() && oneLine() && inside() })
	onMain(func() {
		if b, ok := f.inside.ComputeBounds(pop); !ok || !f.inside.Mapped() || int(b.Y()+b.Height()) > pop.Height() {
			t.Error("the last check button is not in view")
		}
		f.button.Popdown()
	})
	waitFor(t, "the closed filter", func() bool { return !pop.Mapped() })
	onMain(tree.ToggleFilter)
	waitFor(t, "the filter opened in the low window", func() bool { return scrolls() && oneLine() && inside() })
	onMain(func() { win.SetDefaultSize(360, 800) })
	waitFor(t, "the high window", func() bool { return win.Height() == 800 && !scrolls() && oneLine() && inside() })
}

// Escape in the list ends the filter with the search; shown again, the
// filter is back.
func TestGTKEscapeInTheListEndsTheFilter(t *testing.T) {
	needGTK(t)
	tree, _ := filterTree(t)
	all := rows(tree)
	onMain(func() {
		tree.search.filter.set(filter{conditions: []condition{{moreThan, 1, people}}})
		tree.search.filter.button.Popdown()
		tree.FocusEntry()
	})
	waitFor(t, "the focus in the list", func() bool { _, ok := tree.focusedID(); return ok })
	some := rows(tree)
	pressed(t, clicktest.KeyEscape)
	waitFor(t, "all rows", func() bool { return !tree.search.row.Visible() && len(tree.listOrder()) == len(all) })
	onMain(tree.FocusSearch)
	if got := rows(tree); !slices.Equal(got, some) || len(some) >= len(all) {
		t.Errorf("shown again: %v, want %v", got, some)
	}
}

// During a search only the part found is bold, also in one's own channel
// and in the names of people who speak; one's own name stays bold.
func TestGTKOnlyTheHitIsBold(t *testing.T) {
	needGTK(t)
	tree, b := filterTree(t)
	onMain(func() { tree.search.filter.button.Popdown() })
	is := func(l *gtk.Label, want string) bool {
		a := l.Attributes()
		return a != nil && a.String() == want
	}
	const all = "0 4294967295 weight "
	speaker := tree.userRows[2].name
	b.Emit(bus.VoiceActivity{Session: 2, Active: true})
	waitFor(t, "the speaker in bold", func() bool { return is(speaker, all+"bold") })
	typed(t, tree, "lob")
	onMain(func() { tree.setExpanded(1, true) })
	waitFor(t, "the people in the channel", func() bool { return names(tree) == "Root, Lobby, Biscuit, Me" })
	onMain(func() {
		speaker := tree.userRows[2].name
		if !is(speaker, all+"normal") {
			t.Errorf("the speaker: %v", speaker.Attributes())
		}
		if own := tree.channelRows[1].name; !is(own, "0 3 weight heavy\n3 4294967295 weight normal") {
			t.Errorf("one's own channel: %v", own.Attributes())
		}
		if own := tree.userRows[1]; !is(own.name, all+"normal") || !own.root.HasCSSClass("in-search") {
			t.Errorf("one's own name: %v, classes %v", own.name.Attributes(), own.root.CSSClasses())
		}
	})
	typed(t, tree, "")
	waitFor(t, "the speaker in bold again", func() bool { return is(tree.userRows[2].name, all+"bold") })
	onMain(func() {
		if own := tree.userRows[1]; own.root.HasCSSClass("in-search") || is(own.name, all+"normal") {
			t.Errorf("one's own name after the search: %v, classes %v", own.name.Attributes(), own.root.CSSClasses())
		}
	})
}

// Screen readers are told what the fields and tags are for. Asked over
// AT-SPI.
func TestGTKFilterOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKFilterOverATSPI") {
		return
	}
	tree, _ := filterTree(t)
	onMain(func() { tree.search.filter.add.Emit("clicked") })
	root := atspitest.Root(t)
	for _, want := range [][3]string{
		{"combo box", "more than", "Comparison"},
		{"combo box", "people", "What is counted"},
		{"text box", "Number", ""},
		{"button", "Remove filter: more than 0 people", ""},
	} {
		var got []string
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			got = nil
			for _, n := range root.Find(want[0], want[1]) {
				if n.Showing() {
					got = append(got, n.Description())
				}
			}
			if slices.Equal(got, []string{want[2]}) {
				break
			}
		}
		if !slices.Equal(got, []string{want[2]}) {
			t.Errorf("descriptions of the %s %q: %q, want only %q", want[0], want[1], got, want[2])
		}
	}
}
