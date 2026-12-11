package channeltree

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/rendertest"
	"github.com/one337/murmel/internal/ui/resources"
)

// linesTree shows Root 0 with Lobby 1 (me 1, al 3), Games 2 > Team 3 (bob
// 2) > Sprint 4 (eve 6), and Music 5 (gus 8), with the settings st.
func linesTree(t *testing.T, st settings.Settings) (*Tree, *bus.Bus, *gtk.Window) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b := bus.New(nil)
	var tree *Tree
	var win *gtk.Window
	onMain(func() {
		win = gtk.NewWindow()
		win.SetDefaultSize(400, 600)
		tree = NewTree(ctx, b, win)
		tree.UseSettings(ctx, st)
		win.SetChild(tree.Root())
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	b.Emit(bus.Connected{
		SelfSession: 1,
		Channels: []bus.ChannelInfo{ch(0, 0, "Root", 0), ch(1, 0, "Lobby", 0), ch(2, 0, "Games", 1),
			ch(3, 2, "Team", 0), ch(4, 3, "Sprint", 0), ch(5, 0, "Music", 2)},
		Users: []bus.UserInfo{
			{Session: 1, Name: "me", Channel: 1},
			{Session: 3, Name: "al", Channel: 1},
			{Session: 2, Name: "bob", Channel: 3},
			{Session: 6, Name: "eve", Channel: 4},
			{Session: 8, Name: "gus", Channel: 5},
		},
	})
	waitFor(t, "the tree to be built", func() bool {
		return len(tree.userRows) == 5 && !tree.rebuildPending && !tree.rebuildScheduled
	})
	return tree, b, win
}

// rowName names a row of the list for messages.
func (t *Tree) rowName(id rowID) string {
	if id.user {
		return t.model.users[id.id].Name
	}
	return t.model.channels[id.id].info.Name
}

// rowLinesOf returns the lines of row id.
func (t *Tree) rowLinesOf(id rowID) *rowLines {
	switch {
	case id.listener:
		return &t.listenerRows[listenerKey{id.id, id.channel}].lines
	case id.user:
		return &t.userRows[id.id].lines
	}
	return &t.channelRows[id.id].lines
}

// shownLines describes the lines the rows show, in list order:
// "name:lines" per row, "-" where a row shows none (no area or hidden).
func shownLines(t *Tree) string {
	const sign = ".|+L" // none, pass, tee, end
	var parts []string
	for _, id := range t.listOrder() {
		l := t.rowLinesOf(id)
		s := "-"
		if l.area != nil && l.area.Visible() {
			var b strings.Builder
			for _, x := range l.shown.lines {
				b.WriteByte(sign[x])
			}
			s = b.String()
		}
		parts = append(parts, t.rowName(id)+":"+s)
	}
	return strings.Join(parts, " ")
}

// waitLines waits until the rows show want (see shownLines) and no
// rebuild is pending; on timeout it says what they show.
func waitLines(t *testing.T, tree *Tree, what, want string) {
	t.Helper()
	var got string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		ok := false
		onMain(func() {
			got = shownLines(tree)
			ok = got == want && !tree.rebuildPending && !tree.rebuildScheduled
		})
		if ok {
			return
		}
	}
	t.Fatalf("%s: the rows show\n  %s\nwant\n  %s", what, got, want)
}

// TestGTKTreeLinesFollowTheSetting: without the tree-lines setting no row
// makes lines; switched on, every row shows the lines of its place in the
// tree; switched off, they are hidden again.
func TestGTKTreeLinesFollowTheSetting(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	tree, _, _ := linesTree(t, st)
	onMain(func() {
		for _, id := range tree.listOrder() {
			if tree.rowLinesOf(id).area != nil {
				t.Errorf("%s made lines with the setting off", tree.rowName(id))
			}
		}
		st.SetTreeLines(true)
	})
	waitLines(t, tree, "the lines", "Root: Lobby:+ al:|+ me:|L Games:+ Team:|L bob:|.+ Sprint:|.L eve:|..L Music:L gus:.L")
	onMain(func() { st.SetTreeLines(false) })
	waitLines(t, tree, "the lines hidden", "Root:- Lobby:- al:- me:- Games:- Team:- bob:- Sprint:- eve:- Music:- gus:-")
}

// TestGTKTreeLinesFollowTheTree: the lines follow closing and opening a
// channel (by its chevron) and users joining, moving and leaving.
func TestGTKTreeLinesFollowTheTree(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	st.SetTreeLines(true)
	tree, b, _ := linesTree(t, st)
	expect := func(what, want string) {
		t.Helper()
		waitLines(t, tree, what, want)
	}
	expect("the lines", "Root: Lobby:+ al:|+ me:|L Games:+ Team:|L bob:|.+ Sprint:|.L eve:|..L Music:L gus:.L")

	onMain(func() { tree.channelRows[3].chevron.Emit("clicked") }) // close Team
	expect("Team closed", "Root: Lobby:+ al:|+ me:|L Games:+ Team:|L Music:L gus:.L")
	onMain(func() { tree.channelRows[2].chevron.Emit("clicked") }) // close Games
	expect("Games closed", "Root: Lobby:+ al:|+ me:|L Games:+ Music:L gus:.L")
	onMain(func() { tree.channelRows[2].chevron.Emit("clicked") }) // open Games: Team stays closed
	expect("Games open again", "Root: Lobby:+ al:|+ me:|L Games:+ Team:|L Music:L gus:.L")
	onMain(func() { tree.channelRows[3].chevron.Emit("clicked") })
	expect("Team open again", "Root: Lobby:+ al:|+ me:|L Games:+ Team:|L bob:|.+ Sprint:|.L eve:|..L Music:L gus:.L")

	// gus moves to Lobby: Music has no one left, Lobby's line goes on.
	b.Emit(bus.UserUpdated{User: bus.UserInfo{Session: 8, Name: "gus", Channel: 1}})
	expect("gus in Lobby", "Root: Lobby:+ al:|+ gus:|+ me:|L Games:+ Team:|L bob:|.+ Sprint:|.L eve:|..L Music:L")
	// eve leaves: Sprint is empty, bob is the last in Team before Sprint.
	b.Emit(bus.UserRemoved{Session: 6})
	expect("eve gone", "Root: Lobby:+ al:|+ gus:|+ me:|L Games:+ Team:|L bob:|.+ Sprint:|.L Music:L")
	// zed joins Music.
	b.Emit(bus.UserAdded{User: bus.UserInfo{Session: 9, Name: "zed", Channel: 5}})
	expect("zed in Music", "Root: Lobby:+ al:|+ gus:|+ me:|L Games:+ Team:|L bob:|.+ Sprint:|.L Music:L zed:.L")
}

// TestGTKTreeLinesTakeNoInputNorFocus: the lines' areas take no pointer
// input (picking at a line finds the row's content), never get the
// keyboard focus (Tab into the list and the arrow keys through every row)
// and are hidden from assistive technologies, as is their overlay.
func TestGTKTreeLinesTakeNoInputNorFocus(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	st.SetTreeLines(true)
	tree, _, win := linesTree(t, st)
	waitFor(t, "the lines laid out", func() bool {
		a := tree.userRows[6].lines.area
		return a != nil && a.Width() > 0
	})
	isArea := func(w gtk.Widgetter) bool {
		_, ok := coreglib.BaseObject(w).Cast().(*gtk.DrawingArea)
		return ok
	}
	onMain(func() {
		for _, id := range tree.listOrder() {
			l := tree.rowLinesOf(id)
			if l.area == nil {
				t.Errorf("%s: no lines", tree.rowName(id))
				continue
			}
			if l.area.CanTarget() || l.area.Focusable() || l.area.CanFocus() {
				t.Errorf("%s: lines take input (target %v, focusable %v, can-focus %v)", tree.rowName(id),
					l.area.CanTarget(), l.area.Focusable(), l.area.CanFocus())
			}
			if r := l.area.AccessibleRole(); r != gtk.AccessibleRolePresentation {
				t.Errorf("%s: lines have the role %v, want presentation", tree.rowName(id), r)
			}
			if r := l.host.AccessibleRole(); r != gtk.AccessibleRoleNone {
				t.Errorf("%s: the lines' overlay has the role %v, want none", tree.rowName(id), r)
			}
		}
		// Picking at eve's lines (left of her avatar) finds no area.
		area := tree.userRows[6].lines.area
		p, ok := area.ComputePoint(win, graphene.NewPointAlloc().Init(4, float32(area.Height())/2))
		if !ok {
			t.Error("eve's lines not placed")
			return
		}
		if w := win.Pick(float64(p.X()), float64(p.Y()), gtk.PickDefault); w == nil || isArea(w) {
			t.Errorf("picking at eve's lines finds %v", w)
		}
	})
	// The focus: Tab into the list, then down through every row.
	var seen []string
	onMain(func() {
		win.ChildFocus(gtk.DirTabForward)
		for range len(tree.listOrder()) + 2 {
			f := win.Focus()
			if f != nil && isArea(f) {
				t.Error("the keyboard focus is on the lines")
			}
			if f != nil {
				seen = append(seen, fmt.Sprintf("%T", f))
			}
			win.ChildFocus(gtk.DirDown)
		}
	})
	if len(seen) == 0 {
		t.Error("the focus never entered the list")
	}
}

// TestGTKTreeLinesAreDrawn: with the app's stylesheet, a channel's line
// runs under its chevron down past its users (al, then me, its last),
// also through the gap between two rows: there the list looks different
// from 5 px beside the line, where nothing is drawn. Without the setting
// both places look the same.
func TestGTKTreeLinesAreDrawn(t *testing.T) {
	needGTK(t)
	resources.Register()
	st := settings.NewMemory()
	tree, _, win := linesTree(t, st)
	onMain(func() {
		css := gtk.NewCSSProvider()
		css.LoadFromResource("/io/github/one337/murmel/style.css")
		display := gtk.BaseWidget(win).Display()
		gtk.StyleContextAddProviderForDisplay(display, css, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		t.Cleanup(func() { onMain(func() { gtk.StyleContextRemoveProviderForDisplay(display, css) }) })
	})
	type spot struct {
		what string
		x, y int
	}
	// look draws the list and compares, at each place on Lobby's line, the
	// line's pixel with the one 5 px further in (main loop only).
	look := func(wantLine bool) bool {
		chev, ok1 := tree.channelRows[1].chevron.ComputeBounds(tree.list)
		al, ok2 := tree.userRows[3].root.ComputeBounds(tree.list)
		me, ok3 := tree.userRows[1].root.ComputeBounds(tree.list)
		if !ok1 || !ok2 || !ok3 || me.Height() == 0 {
			return false
		}
		x := int(chev.X() + chev.Width()/2)
		spots := []spot{
			{"beside al", x, int(al.Y() + al.Height()/4)},
			{"between al and me", x, int((al.Y() + al.Height() + me.Y()) / 2)},
			{"to me's middle", x, int(me.Y() + me.Height()/2 - 2)},
		}
		px, ok := rendertest.Draw(tree.list)
		if !ok {
			return false
		}
		for _, s := range spots {
			// One pixel wide: the line may lie on x or on the pixel beside it.
			line := false
			ref, _ := px.AtWidget(s.x+5, s.y)
			for dx := -1; dx <= 1; dx++ {
				if c, _ := px.AtWidget(s.x+dx, s.y); c != ref {
					line = true
				}
			}
			if line != wantLine {
				return false
			}
		}
		return true
	}
	waitFor(t, "no lines with the setting off", func() bool { return look(false) })
	onMain(func() { st.SetTreeLines(true) })
	waitFor(t, "Lobby's line beside al, between the rows and to me", func() bool { return look(true) })
	onMain(func() { st.SetTreeLines(false) })
	waitFor(t, "the lines gone again", func() bool { return look(false) })
}

// appStyle loads the app's stylesheet (and extra CSS above it) for the
// display until the test ends; called before the tree is made, as the app
// loads it before its window.
func appStyle(t *testing.T, extra string) {
	t.Helper()
	resources.Register()
	onMain(func() {
		display := gdk.DisplayGetDefault()
		css := gtk.NewCSSProvider()
		css.LoadFromResource("/io/github/one337/murmel/style.css")
		gtk.StyleContextAddProviderForDisplay(display, css, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		var more *gtk.CSSProvider
		if extra != "" {
			more = gtk.NewCSSProvider()
			more.LoadFromString(extra)
			gtk.StyleContextAddProviderForDisplay(display, more, gtk.STYLE_PROVIDER_PRIORITY_USER)
		}
		t.Cleanup(func() {
			onMain(func() {
				gtk.StyleContextRemoveProviderForDisplay(display, css)
				if more != nil {
					gtk.StyleContextRemoveProviderForDisplay(display, more)
				}
			})
		})
	})
}

// TestGTKTreeLinesFollowTheContrast: the lines are the text colour at 25 %,
// and at 50 % with high contrast, where libadwaita raises its border
// opacity from 15 % to 50 % (set here as libadwaita does).
func TestGTKTreeLinesFollowTheContrast(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		what   string
		border string
		alpha  float32
	}{{"normal contrast", "15%", 0.25}, {"high contrast", "50%", 0.5}} {
		appStyle(t, ":root { --border-opacity: "+tt.border+"; }")
		st := settings.NewMemory()
		st.SetTreeLines(true)
		tree, _, _ := linesTree(t, st)
		waitFor(t, "the lines", func() bool { return tree.userRows[1].lines.area != nil })
		onMain(func() {
			c := tree.userRows[1].lines.area.Color()
			fg := tree.list.Color()
			if a := c.Alpha() / fg.Alpha(); a < tt.alpha-0.02 || a > tt.alpha+0.02 {
				t.Errorf("%s: lines at %.2f of the text colour, want %.2f", tt.what, a, tt.alpha)
			}
		})
	}
}

// TestGTKTreeLinesStayWhileDragging: while a user is dragged (the row
// marked as dnd.go marks it), the row's content fades but its lines keep
// their colour, so the channels' lines run on without a gap.
func TestGTKTreeLinesStayWhileDragging(t *testing.T) {
	needGTK(t)
	appStyle(t, "")
	st := settings.NewMemory()
	st.SetTreeLines(true)
	tree, _, _ := linesTree(t, st)
	waitFor(t, "the lines laid out", func() bool {
		a := tree.userRows[3].lines.area
		return a != nil && a.Width() > 0
	})
	// Lobby's line beside al, and al's avatar.
	var lx, ly, ax, ay int
	onMain(func() {
		chev, _ := tree.channelRows[1].chevron.ComputeBounds(tree.list)
		row, _ := tree.userRows[3].root.ComputeBounds(tree.list)
		av, _ := tree.userRows[3].avatar.ComputeBounds(tree.list)
		lx, ly = int(chev.X()+chev.Width()/2), int(row.Y()+row.Height()/4)
		ax, ay = int(av.X()+av.Width()/2), int(av.Y()+av.Height()/2)
	})
	// look returns the most opaque pixel around the line (it may lie on lx
	// or beside it; the list draws no background of its own) and the
	// avatar's pixel (main loop only).
	look := func() (line, avatar [4]byte) {
		px, ok := rendertest.Draw(tree.list)
		if !ok {
			return line, avatar
		}
		for dx := -1; dx <= 1; dx++ {
			if c, _ := px.AtWidget(lx+dx, ly); c[3] > line[3] {
				line = c
			}
		}
		avatar, _ = px.AtWidget(ax, ay)
		return line, avatar
	}
	var line, avatar, line2 [4]byte
	onMain(func() { line, avatar = look() })
	onMain(func() { tree.userRows[3].root.AddCSSClass("dragged") })
	waitFor(t, "al's avatar to fade", func() bool {
		var a [4]byte
		line2, a = look()
		return a != avatar
	})
	if line[3] == 0 {
		t.Error("no line beside al")
	}
	if line2 != line {
		t.Errorf("dragged: the line beside al changed from %v to %v", line, line2)
	}
}

// TestGTKTreeLinesFollowTheStyle: switched to the dark style while shown,
// the lines are drawn again in the new text colour (light on dark).
func TestGTKTreeLinesFollowTheStyle(t *testing.T) {
	needGTK(t)
	appStyle(t, "")
	st := settings.NewMemory()
	st.SetTreeLines(true)
	tree, _, _ := linesTree(t, st)
	t.Cleanup(func() { onMain(func() { adw.StyleManagerGetDefault().SetColorScheme(adw.ColorSchemeDefault) }) })
	// The most opaque pixel of Lobby's line beside al (main loop only).
	line := func() [4]byte {
		var c [4]byte
		chev, ok1 := tree.channelRows[1].chevron.ComputeBounds(tree.list)
		al, ok2 := tree.userRows[3].root.ComputeBounds(tree.list)
		px, ok3 := rendertest.Draw(tree.list)
		if !ok1 || !ok2 || !ok3 {
			return c
		}
		x, y := int(chev.X()+chev.Width()/2), int(al.Y()+al.Height()/4)
		for dx := -1; dx <= 1; dx++ {
			if p, _ := px.AtWidget(x+dx, y); p[3] > c[3] {
				c = p
			}
		}
		return c
	}
	waitFor(t, "a dark line in the light style", func() bool { c := line(); return c[3] > 0 && c[0] < 100 })
	onMain(func() { adw.StyleManagerGetDefault().SetColorScheme(adw.ColorSchemeForceDark) })
	waitFor(t, "a light line in the dark style", func() bool { c := line(); return c[3] > 0 && c[0] > 150 })
}
