package ui

import (
	"slices"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
)

// handleWindow shows a window with the settings st, connected, whose chat
// is a stand-in that needs chatMin px; the test display is 640 px wide,
// so the window gets that width (less than Murmel's usual 900 px). It
// returns the window and the sidebar's width once laid out.
func handleWindow(t *testing.T, st settings.Settings, chatMin int) (*Window, int) {
	t.Helper()
	app, b := testAppWith(t, st)
	w := app.window
	var chat *gtk.Box
	onMain(func() {
		chat = gtk.NewBox(gtk.OrientationVertical, 0)
		chat.SetSizeRequest(chatMin, -1)
		w.Chat().Set(chat)
		// The start page needs more room than the stand-in; the stack
		// asks only for the page it shows.
		w.stack.SetHhomogeneous(false)
		w.Present()
	})
	b.Emit(bus.Connected{})
	var side int
	waitMain(t, "the connected window laid out", func() bool {
		side = w.sidebarPage.Width()
		return w.connected && side > 0 && w.contentPage.Width() >= chatMin
	})
	return w, side
}

// sidebarWidth waits until the sidebar is want px wide (the split view
// gives it the width in its next layout) and fails if it does not get there.
func sidebarWidth(t *testing.T, w *Window, what string, want int) {
	t.Helper()
	var got int
	waitMain(t, what, func() bool {
		got = w.sidebarPage.Width()
		return got == want
	})
	if got != want {
		t.Errorf("%s: sidebar %d px, want %d", what, got, want)
	}
}

// drag drags the handle by dx as the pointer would.
func drag(w *Window, dx float64) {
	onMain(func() {
		d := w.handle.drag
		d.Emit("drag-begin", 3.0, 100.0)
		d.Emit("drag-update", dx/2, 0.0)
		d.Emit("drag-update", dx, 0.0)
		d.Emit("drag-end", dx, 0.0)
	})
}

// press presses key on the focused handle. The handler is called
// directly: emitting key-pressed from Go fails on its return value. The
// probe presses real keys.
func press(w *Window, key uint) {
	onMain(func() { w.handle.key(key) })
}

// limits are the handle's current narrowest and widest sidebar.
func limits(w *Window) (lo, hi int) {
	onMain(func() { lo, hi = w.handle.limits() })
	return lo, hi
}

// handleOnLine waits until the separator line lies at x in the split view
// and the handle over it, as much on either side.
func handleOnLine(t *testing.T, w *Window, x int) {
	t.Helper()
	var line, got int
	waitMain(t, "the handle over the separator line", func() bool {
		line = separatorLine(w)
		p, ok := w.handle.box.ComputePoint(w.split, graphene.NewPointAlloc())
		if !ok {
			return false
		}
		got = int(p.X())
		return line == x && got == x-sidebarHandleWidth/2
	})
	if line != x || got != x-sidebarHandleWidth/2 {
		t.Errorf("separator line at x %d, handle at %d; want the line at %d and the handle at %d",
			line, got, x, x-sidebarHandleWidth/2)
	}
}

// separatorLine is where the split view draws the line between sidebar
// and chat: the chat pane's first pixel, its last one right to left
// (style.css gives it a border there).
func separatorLine(w *Window) int {
	b, ok := gtk.BaseWidget(w.contentPage.Parent()).ComputeBounds(w.split)
	if !ok {
		return -1
	}
	if w.handle.box.Direction() == gtk.TextDirRTL {
		return int(b.X()+b.Width()) - 1
	}
	return int(b.X())
}

const testChat = 100 // px the stand-in chat needs

// Dragging the edge sets the sidebar's width and keeps it; the handle
// follows the edge. Before, the sidebar follows the window as it did.
func TestGTKSidebarHandleDragSetsWidth(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	w, auto := handleWindow(t, st, testChat)
	handleOnLine(t, w, auto)
	onMain(func() {
		b := w.handle.box
		if b.Width() != sidebarHandleWidth || b.Height() != w.split.Height() {
			t.Errorf("handle %d × %d px, want %d px across the whole height (%d px)",
				b.Width(), b.Height(), sidebarHandleWidth, w.split.Height())
		}
		if c := b.Cursor(); c == nil || c.Name() != "col-resize" {
			t.Error("the pointer over the handle is not the one for resizing columns")
		}
	})
	drag(w, 60)
	sidebarWidth(t, w, "the sidebar after dragging 60 px", auto+60)
	if got := st.SidebarWidth(); got != auto+60 {
		t.Errorf("kept width %d, want %d", got, auto+60)
	}
	handleOnLine(t, w, auto+60)
	// Assistive technologies hear the width the sidebar got.
	lo, hi := limits(w)
	var told [3]int
	waitMain(t, "the new width told to assistive technologies", func() bool {
		told = w.handle.shown
		return told == [3]int{lo, hi, auto + 60}
	})
	if told != [3]int{lo, hi, auto + 60} {
		t.Errorf("told min, max, width %v, want %v", told, [3]int{lo, hi, auto + 60})
	}
	drag(w, -40)
	sidebarWidth(t, w, "the sidebar after dragging back 40 px", auto+20)
	if got := st.SidebarWidth(); got != auto+20 {
		t.Errorf("kept width %d, want %d", got, auto+20)
	}
}

// The sidebar stays between its narrowest (the room its own content
// needs, at least minDraggedSidebarWidth) and the width that leaves the
// chat the room it needs; a drag beyond stops there.
func TestGTKSidebarHandleDragStopsAtLimits(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	w, _ := handleWindow(t, st, testChat)
	lo, hi := limits(w)
	var sideMin, contentMin, split int
	onMain(func() {
		sideMin, _, _, _ = w.sidebarPage.Measure(gtk.OrientationHorizontal, -1)
		// The chat's pane: the page and the separator line.
		contentMin, _, _, _ = gtk.BaseWidget(w.contentPage.Parent()).Measure(gtk.OrientationHorizontal, -1)
		split = w.split.Width()
	})
	if want := max(minDraggedSidebarWidth, sideMin); lo != want {
		t.Errorf("narrowest %d px, want %d", lo, want)
	}
	if want := split - contentMin; hi != want {
		t.Errorf("widest %d px, want %d (window %d less the chat's %d px)", hi, want, split, contentMin)
	}
	drag(w, 2000)
	sidebarWidth(t, w, "the sidebar dragged far to the right", hi)
	if got := st.SidebarWidth(); got != hi {
		t.Errorf("kept width %d, want %d", got, hi)
	}
	onMain(func() {
		if got := w.contentPage.Width(); got < testChat {
			t.Errorf("chat %d px wide, less than the %d px it needs", got, testChat)
		}
	})
	drag(w, -2000)
	sidebarWidth(t, w, "the sidebar dragged far to the left", lo)
	if got := st.SidebarWidth(); got != lo {
		t.Errorf("kept width %d, want %d", got, lo)
	}
}

// dragThreshold is how far the pointer moves before a press drags.
func dragThreshold(t *testing.T) int {
	t.Helper()
	var d int
	onMain(func() {
		d = gtk.SettingsGetDefault().ObjectProperty("gtk-dnd-drag-threshold").(int)
	})
	if d <= 0 {
		t.Fatalf("drag threshold %d px", d)
	}
	return d
}

// click presses and releases on the handle as GTK reports it, the
// pointer shaking by the offsets given in between; n counts the presses
// of a double-click.
func click(w *Window, n int, shake ...float64) {
	onMain(func() {
		w.handle.drag.Emit("drag-begin", 4.0, 100.0)
		w.handle.click.Emit("pressed", n, 4.0, 100.0)
		dx := 0.0
		for _, dx = range shake {
			w.handle.drag.Emit("drag-update", dx, 1.0)
		}
		w.handle.click.Emit("released", n, 4.0+dx, 101.0)
		w.handle.drag.Emit("drag-end", dx, 1.0)
	})
}

// A press whose pointer moves no further than the drag threshold leaves
// the edge where it is; past it the edge follows the pointer from the
// press on.
func TestGTKSidebarHandleDragThreshold(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	w, auto := handleWindow(t, st, testChat)
	d := float64(dragThreshold(t))
	click(w, 1, 1, -2, d, -d)
	onMain(func() {
		if w.handle.set != 0 {
			t.Errorf("a click shaking up to %v px gave the sidebar %d px", d, w.handle.set)
		}
	})
	if got := st.SidebarWidth(); got != 0 {
		t.Errorf("a click shaking up to %v px kept width %d", d, got)
	}
	// Up and down along the line does not drag either.
	onMain(func() {
		w.handle.drag.Emit("drag-begin", 4.0, 100.0)
		w.handle.drag.Emit("drag-update", 0.0, 4*d)
		w.handle.drag.Emit("drag-end", 0.0, 4*d)
	})
	if got := st.SidebarWidth(); got != 0 {
		t.Errorf("a drag along the line kept width %d", got)
	}
	onMain(func() {
		w.handle.drag.Emit("drag-begin", 4.0, 100.0)
		w.handle.drag.Emit("drag-update", d, 0.0)
		w.handle.drag.Emit("drag-update", d+1, 0.0)
		w.handle.drag.Emit("drag-end", d+1, 0.0)
	})
	sidebarWidth(t, w, "the sidebar dragged just past the threshold", auto+int(d)+1)
	if got := st.SidebarWidth(); got != auto+int(d)+1 {
		t.Errorf("kept width %d, want %d", got, auto+int(d)+1)
	}
}

// Double-click returns to the width that follows the window and forgets
// the dragged one, also when the pointer shakes a little; a click keeps
// the width, and the second press does not drag even when the pointer
// moves on.
func TestGTKSidebarHandleDoubleClickResets(t *testing.T) {
	needGTK(t)
	auto := func() int {
		_, a := handleWindow(t, settings.NewMemory(), testChat)
		return a
	}()
	st := settings.NewMemory()
	st.SetSidebarWidth(auto + 50)
	w, _ := handleWindow(t, st, testChat)
	sidebarWidth(t, w, "the kept width", auto+50)
	d := float64(dragThreshold(t))
	click(w, 1, 1, 2)
	if got := st.SidebarWidth(); got != auto+50 {
		t.Errorf("a click changed the kept width to %d", got)
	}
	click(w, 2, -1, 1, 3*d)
	sidebarWidth(t, w, "the sidebar after a double-click", auto)
	if got := st.SidebarWidth(); got != 0 {
		t.Errorf("kept width %d after a double-click, want 0", got)
	}
	// The next press drags again.
	drag(w, 30)
	sidebarWidth(t, w, "the sidebar dragged after the double-click", auto+30)
}

// The arrow keys move the edge in steps, Home and End take it to the
// narrowest and the widest; each change is kept. Other keys pass.
func TestGTKSidebarHandleKeys(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	w, auto := handleWindow(t, st, testChat)
	lo, hi := limits(w)
	for _, k := range []struct {
		name string
		key  uint
		want int
	}{
		{"Right", gdk.KEY_Right, auto + sidebarKeyStep},
		{"Right", gdk.KEY_Right, auto + 2*sidebarKeyStep},
		{"Left", gdk.KEY_Left, auto + sidebarKeyStep},
		{"Home", gdk.KEY_Home, lo},
		{"Left at the narrowest", gdk.KEY_Left, lo},
		{"End", gdk.KEY_End, hi},
		{"Right at the widest", gdk.KEY_Right, hi},
		{"keypad Left", gdk.KEY_KP_Left, hi - sidebarKeyStep},
		{"keypad Right", gdk.KEY_KP_Right, hi},
		{"keypad Home", gdk.KEY_KP_Home, lo},
		{"keypad End", gdk.KEY_KP_End, hi},
	} {
		press(w, k.key)
		sidebarWidth(t, w, "the sidebar after "+k.name, k.want)
		if got := st.SidebarWidth(); got != k.want {
			t.Errorf("after %s: kept width %d, want %d", k.name, got, k.want)
		}
	}
	var handled bool
	onMain(func() { handled = w.handle.key(gdk.KEY_a) })
	if handled {
		t.Error("the handle took the key a")
	}
}

// In a right-to-left layout the sidebar is on the right: dragging to the
// left and the Left key widen it, the handle lies on its left edge.
func TestGTKSidebarHandleRightToLeft(t *testing.T) {
	needGTK(t)
	// Widgets take the default direction (the language's) unless told
	// otherwise.
	onMain(func() { gtk.WidgetSetDefaultDirection(gtk.TextDirRTL) })
	t.Cleanup(func() { onMain(func() { gtk.WidgetSetDefaultDirection(gtk.TextDirLTR) }) })
	st := settings.NewMemory()
	app, b := testAppWith(t, st)
	w := app.window
	onMain(func() {
		chat := gtk.NewBox(gtk.OrientationVertical, 0)
		chat.SetSizeRequest(testChat, -1)
		w.Chat().Set(chat)
		w.stack.SetHhomogeneous(false)
		w.Present()
	})
	b.Emit(bus.Connected{})
	var auto int
	waitMain(t, "the connected window laid out", func() bool {
		auto = w.sidebarPage.Width()
		return w.connected && auto > 0
	})
	drag(w, -60)
	sidebarWidth(t, w, "the sidebar after dragging 60 px to the left", auto+60)
	press(w, gdk.KEY_Left)
	sidebarWidth(t, w, "the sidebar after Left", auto+60+sidebarKeyStep)
	press(w, gdk.KEY_Right)
	sidebarWidth(t, w, "the sidebar after Right", auto+60)
	var split int
	onMain(func() { split = w.split.Width() })
	handleOnLine(t, w, split-(auto+60)-1)
}

// A kept width comes back with the next window; one below the narrowest
// (edited by hand) gives the narrowest.
func TestGTKSidebarHandleRestoresWidth(t *testing.T) {
	needGTK(t)
	_, auto := handleWindow(t, settings.NewMemory(), testChat)
	st := settings.NewMemory()
	st.SetSidebarWidth(auto + 30)
	w, _ := handleWindow(t, st, testChat)
	sidebarWidth(t, w, "the sidebar of a new window", auto+30)

	st = settings.NewMemory()
	st.SetSidebarWidth(50)
	w, _ = handleWindow(t, st, testChat)
	lo, _ := limits(w)
	sidebarWidth(t, w, "the sidebar of a new window with 50 px kept", lo)
}

// A window too narrow for the kept width keeps the chat at the width it
// needs: the sidebar gets less, and the kept width returns when there is
// room again.
func TestGTKSidebarHandleNarrowerWindow(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	w, _ := handleWindow(t, st, testChat)
	_, hi := limits(w)
	st.SetSidebarWidth(hi - 20)
	w, _ = handleWindow(t, st, testChat+60)
	_, hi2 := limits(w)
	if hi2 >= hi-20 {
		t.Fatalf("widest %d px with the wider chat; the test needs less than %d", hi2, hi-20)
	}
	sidebarWidth(t, w, "the sidebar beside a wider chat", hi2)
	if got := st.SidebarWidth(); got != hi-20 {
		t.Errorf("kept width %d, want %d", got, hi-20)
	}
	onMain(func() {
		chat := gtk.NewBox(gtk.OrientationVertical, 0)
		chat.SetSizeRequest(testChat, -1)
		w.Chat().Set(chat)
	})
	sidebarWidth(t, w, "the sidebar with room again", hi-20)
}

// In the narrow layout sidebar and chat take turns: there is no edge to
// drag; back in the wide layout it returns.
func TestGTKSidebarHandleHiddenWhenNarrow(t *testing.T) {
	needGTK(t)
	w, _ := handleWindow(t, settings.NewMemory(), testChat)
	onMain(func() {
		if !w.handle.box.IsVisible() {
			t.Error("the handle is hidden in a wide window")
		}
		w.setCollapsed(true)
		if w.handle.box.IsVisible() {
			t.Error("the handle shows in the narrow layout")
		}
		w.setCollapsed(false)
		if !w.handle.box.IsVisible() {
			t.Error("the handle stays hidden after the wide layout returned")
		}
	})
}

// The handle is a separator for assistive technologies, named, with the
// sidebar width as its value; Tab reaches it, a click does not focus it.
func TestGTKSidebarHandleAccessible(t *testing.T) {
	needGTK(t)
	w, _ := handleWindow(t, settings.NewMemory(), testChat)
	waitMain(t, "the width told to assistive technologies", func() bool {
		return gtk.TestAccessibleHasProperty(w.handle.box, gtk.AccessiblePropertyValueNow)
	})
	onMain(func() {
		b := w.handle.box
		if got := b.AccessibleRole(); got != gtk.AccessibleRoleSeparator {
			t.Errorf("role %v, want separator", got)
		}
		for _, p := range []gtk.AccessibleProperty{
			gtk.AccessiblePropertyLabel, gtk.AccessiblePropertyOrientation,
			gtk.AccessiblePropertyValueMin, gtk.AccessiblePropertyValueMax, gtk.AccessiblePropertyValueNow,
		} {
			if !gtk.TestAccessibleHasProperty(b, p) {
				t.Errorf("the handle has no %v", p)
			}
		}
		if !b.Focusable() || b.FocusOnClick() {
			t.Errorf("focusable %v, focus on click %v; want reachable by Tab only", b.Focusable(), b.FocusOnClick())
		}
	})
}

// Tab reaches the handle on the window's own focus chain, from the
// window's start; Shift+Tab comes back to it.
func TestGTKSidebarHandleOnTheTabChain(t *testing.T) {
	needGTK(t)
	w, _ := handleWindow(t, settings.NewMemory(), testChat)
	for _, dir := range []gtk.DirectionType{gtk.DirTabForward, gtk.DirTabBackward} {
		var steps int
		var reached bool
		onMain(func() {
			w.SetFocus(nil)
			for steps = 1; steps <= 200; steps++ {
				w.ChildFocus(dir)
				if f := w.Focus(); f != nil && sameWidget(f, w.handle.box) {
					reached = true
					return
				}
			}
		})
		if !reached {
			t.Errorf("%v: the focus chain never reached the handle", dir)
		}
	}
}

// GTK gives a drag's offsets relative to the handle, which moves with the
// edge: after the edge followed the first 30 px, a pointer 60 px from
// where it began is reported 30 px from the handle's new place.
func TestGTKSidebarHandleDragFollowsThePointer(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	w, auto := handleWindow(t, st, testChat)
	onMain(func() {
		w.handle.drag.Emit("drag-begin", 3.0, 100.0)
		w.handle.drag.Emit("drag-update", 30.0, 0.0)
	})
	sidebarWidth(t, w, "the sidebar after the first 30 px", auto+30)
	handleOnLine(t, w, auto+30)
	onMain(func() {
		w.handle.drag.Emit("drag-update", 30.0, 0.0)
		w.handle.drag.Emit("drag-end", 30.0, 0.0)
	})
	sidebarWidth(t, w, "the sidebar 60 px further", auto+60)
	if got := st.SidebarWidth(); got != auto+60 {
		t.Errorf("kept width %d, want %d", got, auto+60)
	}
}

// F8 takes the keyboard focus to the handle and from there back to where
// it was, as for the handle of a GtkPaned; not in the narrow layout and
// not while a dialog is open.
func TestGTKSidebarHandleF8(t *testing.T) {
	needGTK(t)
	app, b := testAppWith(t, settings.NewMemory())
	w := app.window
	var field *gtk.Button
	onMain(func() {
		if accels := app.AccelsForAction("win.sidebar-edge"); !slices.Contains(accels, "F8") {
			t.Errorf("sidebar-edge keys %v, want F8", accels)
		}
		field = gtk.NewButtonWithLabel("message field")
		field.SetSizeRequest(testChat, -1)
		w.Chat().Set(field)
		w.stack.SetHhomogeneous(false)
		w.Present()
	})
	b.Emit(bus.Connected{})
	waitMain(t, "the connected window laid out", func() bool { return w.connected && field.Mapped() && w.handle.box.Mapped() })
	f8 := func() { onMain(func() { gtk.BaseWidget(w).ActivateAction("win.sidebar-edge", nil) }) }
	focusOn := func(what string, want gtk.Widgetter) {
		t.Helper()
		onMain(func() {
			if f := w.Focus(); f == nil || !sameWidget(f, want) {
				t.Errorf("%s: focus not where it should be", what)
			}
		})
	}
	// Nothing has the focus yet: F8 goes to the handle and stays there.
	onMain(func() { w.SetFocus(nil) })
	f8()
	focusOn("F8 with nothing focused", w.handle.box)
	f8()
	focusOn("F8 again with nothing to go back to", w.handle.box)

	onMain(func() { field.GrabFocus() })
	f8()
	focusOn("F8 from the chat", w.handle.box)
	f8()
	focusOn("F8 on the handle", field)

	var dialog *adw.Dialog
	onMain(func() {
		dialog = adw.NewDialog()
		dialog.SetChild(gtk.NewButtonWithLabel("dialog"))
		dialog.Present(w)
	})
	waitMain(t, "the dialog shown with the focus", func() bool { return w.VisibleDialog() != nil && w.Focus() != nil })
	var before gtk.Widgetter
	onMain(func() { before = w.Focus() })
	f8()
	onMain(func() {
		if f := w.Focus(); before == nil || f == nil || !sameWidget(f, before) || sameWidget(f, w.handle.box) {
			t.Error("F8 with a dialog open moved the focus")
		}
	})
	onMain(func() { dialog.ForceClose() })
	waitMain(t, "the dialog closed", func() bool { return w.VisibleDialog() == nil })

	onMain(func() { w.setCollapsed(true) })
	waitMain(t, "the handle hidden", func() bool { return !w.handle.box.Mapped() })
	onMain(func() { field.GrabFocus() })
	f8()
	focusOn("F8 in the narrow layout", field)
}
