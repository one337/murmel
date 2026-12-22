package connection

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/clicktest"
	"github.com/one337/murmel/internal/ui/gsignaltest"
)

// order is the usernames of the rows as the list shows them, checked
// against the widgets.
func (x *managerFixture) order(t *testing.T) string {
	t.Helper()
	var rows, shown []string
	onMain(func() {
		for i, r := range x.s.rows {
			rows = append(rows, r.entry.Username)
			if w := x.s.list.RowAtIndex(i); w != nil && sameWidget(w, r.row) {
				shown = append(shown, r.entry.Username)
			}
		}
	})
	if !slices.Equal(rows, shown) {
		t.Errorf("the list shows %q in their places, want %q", shown, rows)
	}
	return strings.Join(rows, "")
}

// stored is the usernames of the saved connections as the setting has them.
func (x *managerFixture) stored() string {
	s := ""
	for _, e := range x.servers() {
		s += e.Username
	}
	return s
}

// startMoving chooses "Move…" in the menu of e's row and waits for the bar.
func (x *managerFixture) startMoving(t *testing.T, e settings.ServerEntry) {
	t.Helper()
	waitUntil(t, "the dialog", func() (ok bool) {
		onMain(func() { ok = x.s.list.Mapped() && x.s.list.Height() > 0 })
		return ok
	})
	onMain(func() {
		if !rowMenu(x.s.rowFor(accountOf(e))).ActivateAction("saved.move", nil) {
			t.Error("the menu has no entry to move the connection")
		}
	})
	waitUntil(t, "the move to start", x.moving)
}

func (x *managerFixture) moving() (on bool) {
	onMain(func() { on = x.s.moving != nil && x.s.moveBar.Widget().IsVisible() })
	return on
}

// key presses keyval where the page takes keys for moving; it reports
// whether they were taken.
func (x *managerFixture) key(keyval uint, state gdk.ModifierType) (taken bool) {
	onMain(func() {
		page := x.s.scroll.Ancestor(adw.GTypeToolbarView).(*adw.ToolbarView)
		emitOnController(page, func(c gtk.EventControllerer) bool {
			k, ok := c.(*gtk.EventControllerKey)
			taken = ok && gsignaltest.EmitKeyPressed(k, keyval, 0, uint(state))
			return taken
		})
	})
	return taken
}

// barButton is the bar's button with this label or tooltip.
func (x *managerFixture) barButton(t *testing.T, name string) *gtk.Button {
	t.Helper()
	var found *gtk.Button
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		if b, ok := w.(*gtk.Button); ok && (b.Label() == name || b.TooltipText() == name) {
			found = b
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(c)
		}
	}
	onMain(func() { walk(x.s.moveBar.Widget()) })
	if found == nil {
		t.Fatalf("the bar has no button %q", name)
	}
	return found
}

func (x *managerFixture) rowFocused(e settings.ServerEntry) (on bool) {
	onMain(func() { on = x.s.rowFor(accountOf(e)).row.HasFocus() })
	return on
}

// The keys move the row in the list only; Enter keeps its place, and
// nothing is stored before.
func TestGTKMoveSavedWithTheKeys(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	x.startMoving(t, editB)
	onMain(func() {
		r := x.s.rowFor(accountOf(editB))
		if got := x.s.moveBar.Title(); got != "Move Bee" {
			t.Errorf("the bar says %q", got)
		}
		if !r.row.HasFocus() || !r.badge.IsVisible() || r.more.IsVisible() {
			t.Errorf("focus %v, mark %v, More %v", r.row.HasFocus(), r.badge.IsVisible(), r.more.IsVisible())
		}
	})
	for _, step := range []struct {
		key  uint
		want string
	}{
		{gdk.KEY_Up, "bac"}, {gdk.KEY_Up, "bac"}, {gdk.KEY_Down, "abc"}, {gdk.KEY_KP_Down, "acb"}, {gdk.KEY_Down, "acb"},
		{gdk.KEY_Home, "bac"}, {gdk.KEY_End, "acb"}, {gdk.KEY_space, "acb"}, {gdk.KEY_Page_Up, "acb"}, {gdk.KEY_Right, "acb"},
	} {
		if !x.key(step.key, 0) {
			t.Errorf("%s goes on to the list", gdk.KeyvalName(step.key))
		}
		if got := x.order(t); got != step.want {
			t.Errorf("after %s the list is %s, want %s", gdk.KeyvalName(step.key), got, step.want)
		}
		if !x.rowFocused(editB) {
			t.Errorf("%s takes the focus from the row", gdk.KeyvalName(step.key))
		}
	}
	if got := x.stored(); got != "abc" {
		t.Errorf("stored before it was kept: %s", got)
	}
	x.key(gdk.KEY_Return, 0)
	if x.moving() || x.order(t) != "acb" || x.stored() != "acb" || !x.rowFocused(editB) {
		t.Errorf("after Enter: moving %v, shown %s, stored %s, focus %v", x.moving(), x.order(t), x.stored(), x.rowFocused(editB))
	}
	onMain(func() {
		r := x.s.rowFor(accountOf(editB))
		if r.badge.IsVisible() || !r.more.IsVisible() || r.row.HasCSSClass("moving") {
			t.Error("the row is still marked")
		}
	})
	if x.key(gdk.KEY_Up, 0) || x.key(gdk.KEY_Escape, 0) {
		t.Error("the keys are taken after the move")
	}
}

// Every move ends up the same in the list and the setting, also with a
// connection that was saved meanwhile and that the dialog does not show.
func TestGTKMoveSavedStoresTheShownPlace(t *testing.T) {
	needGTK(t)
	entries := []settings.ServerEntry{editA, editB, editC, {Name: "d@127.0.0.1:4", Host: "127.0.0.1", Port: 4, Username: "d"}}
	for from, e := range entries {
		for to := range entries {
			x := openManager(t, entries...)
			hidden := settings.ServerEntry{Name: "x@127.0.0.1:9", Host: "127.0.0.1", Port: 9, Username: "x"}
			onMain(func() { x.c.settings.SetServers(append(slices.Clone(entries), hidden)) })
			x.startMoving(t, e)
			onMain(func() { x.s.moveTo(to) })
			x.key(gdk.KEY_Return, 0)
			if got, want := x.stored(), x.order(t)+"x"; got != want {
				t.Errorf("%d to %d: stored %s, want %s", from, to, got, want)
			}
			onMain(func() {
				if at := x.s.index(x.s.rowFor(accountOf(e))); at != to {
					t.Errorf("%d to %d: shown at %d", from, to, at)
				}
				x.dialog.ForceClose()
			})
		}
	}
}

// Escape puts the row back and leaves the dialog open, also from a button
// of the bar.
func TestGTKMoveSavedEscape(t *testing.T) {
	needGTK(t)
	for _, onBar := range []bool{false, true} {
		x := openManager(t)
		x.startMoving(t, editC)
		x.key(gdk.KEY_Home, 0)
		if onBar {
			x.key(gdk.KEY_Tab, 0)
			if x.rowFocused(editC) || !x.moving() {
				t.Fatalf("Tab: focus on the row %v, moving %v", x.rowFocused(editC), x.moving())
			}
		}
		x.key(gdk.KEY_Escape, 0)
		if x.moving() || x.order(t) != "abc" || x.stored() != "abc" || !x.rowFocused(editC) {
			t.Errorf("bar %v: moving %v, shown %s, stored %s, focus %v", onBar, x.moving(), x.order(t), x.stored(), x.rowFocused(editC))
		}
		onMain(func() {
			if !x.dialog.Mapped() {
				t.Error("the dialog closed")
			}
		})
	}
}

// Clicks on the bar's buttons move, keep and cancel; they do not end the
// move by taking the focus. The arrows end at the ends of the list.
func TestGTKMoveSavedWithTheBar(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	x.startMoving(t, editB)
	onMain(func() { x.s.showMoving() })
	click := func(name string) {
		t.Helper()
		b := x.barButton(t, name)
		clickOn(t, name, func() gtk.Widgetter { return b })
		time.Sleep(100 * time.Millisecond)
	}
	arrows := func() (on [2]bool) {
		up, down := x.barButton(t, "Move Up"), x.barButton(t, "Move Down")
		onMain(func() { on = [2]bool{up.IsSensitive(), down.IsSensitive()} })
		return on
	}
	for _, step := range []struct {
		button, want string
		arrows       [2]bool
	}{
		{"Move Down", "acb", [2]bool{true, false}},
		{"Move Up", "abc", [2]bool{true, true}},
		{"Move Up", "bac", [2]bool{false, true}},
	} {
		click(step.button)
		if got := x.order(t); got != step.want || !x.moving() || arrows() != step.arrows || !x.rowFocused(editB) {
			t.Errorf("%s: shown %s, moving %v, arrows %v, focus on the row %v, want %+v", step.button, got, x.moving(), arrows(), x.rowFocused(editB), step)
		}
	}
	if got := x.stored(); got != "abc" {
		t.Errorf("stored before it was kept: %s", got)
	}
	click("Done")
	if x.moving() || x.stored() != "bac" {
		t.Errorf("Done: moving %v, stored %s", x.moving(), x.stored())
	}

	x.startMoving(t, editB)
	click("Move Down")
	click("Cancel")
	if x.moving() || x.order(t) != "bac" || x.stored() != "bac" {
		t.Errorf("Cancel: moving %v, shown %s, stored %s", x.moving(), x.order(t), x.stored())
	}
}

// An arrow pressed with the keyboard keeps the focus until it leads
// nowhere; then the row has it, and the move goes on. While a button has the
// focus, Enter and the arrow keys are its own.
func TestGTKMoveSavedArrowAtTheEnd(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	x.startMoving(t, editA)
	down := x.barButton(t, "Move Down")
	onMain(func() {
		down.GrabFocus()
		down.Activate()
	})
	waitUntil(t, "the first step", func() bool { return x.order(t) == "bac" })
	onMain(func() {
		if !down.HasFocus() || x.s.moving == nil {
			t.Errorf("focus on the arrow %v, moving %v", down.HasFocus(), x.s.moving != nil)
		}
	})
	for _, key := range []uint{gdk.KEY_Return, gdk.KEY_space, gdk.KEY_Up} {
		if x.key(key, 0) {
			t.Errorf("%s on the arrow is taken", gdk.KeyvalName(key))
		}
	}
	time.Sleep(400 * time.Millisecond) // the button is still pressed for a moment
	onMain(func() { down.Activate() })
	waitUntil(t, "the second step", func() bool { return x.order(t) == "bca" })
	if !x.moving() || !x.rowFocused(editA) {
		t.Errorf("at the end: moving %v, focus on the row %v", x.moving(), x.rowFocused(editA))
	}
}

// Tab goes round between the row and the bar.
func TestGTKMoveSavedTab(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	x.startMoving(t, editB)
	for _, dir := range []struct {
		key  uint
		mods gdk.ModifierType
	}{{gdk.KEY_Tab, 0}, {gdk.KEY_ISO_Left_Tab, gdk.ShiftMask}} {
		n := 0
		for ; n < 10; n++ {
			if !x.key(dir.key, dir.mods) || !x.moving() {
				t.Fatalf("%s: Tab leaves the move", gdk.KeyvalName(dir.key))
			}
			if x.rowFocused(editB) {
				break
			}
		}
		if n != 4 { // the arrows, Cancel and Done
			t.Errorf("%s: back on the row after %d buttons, want 4", gdk.KeyvalName(dir.key), n)
		}
	}
	if x.key(gdk.KEY_Tab, gdk.ControlMask) {
		t.Error("Ctrl+Tab is taken")
	}
}

// Whatever else the user turns to puts the row back. A click on another
// connection does only that; other clicks do what they are for.
func TestGTKMoveSavedCancels(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name string
		do   func(t *testing.T, x *managerFixture)
		page string
	}{
		{"a click on another connection", func(t *testing.T, x *managerFixture) {
			clickOn(t, "the row", func() gtk.Widgetter { return labelOf(x.s.rowFor(accountOf(editA)).row, "a@127.0.0.1:1") })
		}, listPageTag},
		{"a click on another connection's More button", func(t *testing.T, x *managerFixture) {
			clickOn(t, "More", func() gtk.Widgetter { return x.s.rowFor(accountOf(editA)).more })
		}, listPageTag},
		{"a click on New Connection", func(t *testing.T, x *managerFixture) {
			clickOn(t, "New Connection", func() gtk.Widgetter { return x.mgr.newRow })
		}, formPageTag},
		{"the focus going elsewhere", func(_ *testing.T, x *managerFixture) { onMain(func() { x.mgr.newRow.GrabFocus() }) }, listPageTag},
		{"the row's menu", func(_ *testing.T, x *managerFixture) {
			onMain(func() { openContextMenu(x.s.rowFor(accountOf(editC)), "Menu key").Popdown() })
		}, listPageTag},
		{"a drag", func(t *testing.T, x *managerFixture) {
			px, py := standsStill(t, "the handle", func() gtk.Widgetter {
				return findImage(x.s.rowFor(accountOf(editC)).row, "list-drag-handle-symbolic")
			})
			if err := clicktest.Drag(px, py, py+30); err != nil {
				t.Fatal(err)
			}
		}, listPageTag},
	} {
		t.Run(tt.name, func(t *testing.T) {
			x := openManager(t)
			started := make(chan struct{}, 4)
			bus.SubscribeCtx(t.Context(), x.c.appBus, func(bus.ConnectionStarting) { started <- struct{}{} })
			x.startMoving(t, editC)
			x.key(gdk.KEY_Up, 0)
			tt.do(t, x)
			waitUntil(t, "the move to end", func() bool { return !x.moving() })
			time.Sleep(200 * time.Millisecond) // longer than a click takes to connect
			if x.order(t) != "abc" || x.stored() != "abc" {
				t.Errorf("shown %s, stored %s", x.order(t), x.stored())
			}
			if got := x.shows(); got != tt.page {
				t.Errorf("page %q, want %q", got, tt.page)
			}
			if len(started) != 0 {
				t.Error("connects")
			}
			onMain(func() {
				if x.s.rowFor(accountOf(editA)).more.Popover().IsVisible() {
					t.Error("the other connection's menu opened")
				}
			})
		})
	}
}

// A click on the row being moved neither connects nor ends the move.
func TestGTKMoveSavedClickOnTheRow(t *testing.T) {
	needGTK(t)
	x := openManager(t)
	started := make(chan struct{}, 4)
	bus.SubscribeCtx(t.Context(), x.c.appBus, func(bus.ConnectionStarting) { started <- struct{}{} })
	x.startMoving(t, editB)
	clickOn(t, "the row", func() gtk.Widgetter { return labelOf(x.s.rowFor(accountOf(editB)).row, "Bee") })
	time.Sleep(200 * time.Millisecond)
	if !x.moving() || len(started) != 0 {
		t.Errorf("moving %v, connecting %v", x.moving(), len(started) != 0)
	}
}

// Closing the dialog while a row is moved stores nothing, and everything
// is freed.
func TestGTKMoveSavedAndClose(t *testing.T) {
	needGTK(t)
	catchWarnings(t, "still has children left")
	x := openManager(t)
	win := x.c.win.(*adw.Window)
	watches := func() (n uint) {
		onMain(func() { n = win.ObserveControllers().NItems() })
		return n
	}
	before := watches()
	x.startMoving(t, editB)
	x.key(gdk.KEY_Up, 0)
	if watches() == before {
		t.Error("nothing watches for clicks elsewhere")
	}
	st := x.c.settings
	var w leakWatch
	onMain(func() {
		for _, r := range x.s.rows {
			w.rows.add(r.row)
			watchStruct(&w, r)
		}
		x.dialog.ForceClose()
	})
	w.dialogs.add(x.dialog)
	waitUntil(t, "the watch to end", func() bool { return watches() == before })
	if s := st.Servers(); !slices.Equal(s, []settings.ServerEntry{editA, editB, editC}) {
		t.Errorf("stored %+v", s)
	}
	*x = managerFixture{}
	w.check(t, "a dialog closed while moving a connection")
}

// With a single connection there is nothing to move past.
func TestGTKMoveSavedNeedsTwo(t *testing.T) {
	needGTK(t)
	x := openManager(t, editA, editB)
	enabled := func() (on bool) {
		onMain(func() { on = x.s.rows[0].move.Enabled() })
		return on
	}
	if !enabled() {
		t.Error("two connections cannot be moved")
	}
	onMain(func() { rowMenu(x.s.rowFor(accountOf(editB))).ActivateAction("saved.forget", nil) })
	if enabled() {
		t.Error("the only connection can be moved")
	}
	onMain(func() { x.s.add(editC) })
	if !enabled() {
		t.Error("with a second one again it cannot be moved")
	}
}

// The page scrolls along with the row, also when the next key comes while it
// still does.
func TestGTKMoveSavedScrollsAlong(t *testing.T) {
	needGTK(t)
	var entries []settings.ServerEntry
	for i := range 40 {
		u := fmt.Sprintf("u%d", i)
		entries = append(entries, settings.ServerEntry{Name: u + "@127.0.0.1:1", Host: "127.0.0.1", Port: 1, Username: u})
	}
	x := openManager(t, entries...)
	x.startMoving(t, entries[0])
	inView := func() (ok bool) {
		onMain(func() {
			r, ok2 := x.s.rowFor(accountOf(entries[0])).row.ComputeBounds(x.s.scroll)
			ok = ok2 && r.Y() >= 0 && int(r.Y()+r.Height()) <= x.s.scroll.Height()
		})
		return ok
	}
	for frames := range 5 {
		for _, key := range []uint{gdk.KEY_End, gdk.KEY_Home} {
			x.key(key, 0)
			for range frames {
				waitFrames(t, x.dialog)
			}
			if key == gdk.KEY_End {
				continue
			}
			time.Sleep(300 * time.Millisecond) // longer than GTK scrolls
			if !inView() {
				t.Errorf("Home %d frames after End: the row is out of view", 3*frames)
			}
			x.key(gdk.KEY_End, 0)
			time.Sleep(300 * time.Millisecond)
			if !inView() {
				t.Errorf("End %d frames later: the row is out of view", 3*frames)
			}
		}
	}
}
