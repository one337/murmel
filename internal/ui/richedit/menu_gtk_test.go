package richedit

import (
	"runtime"
	"strings"
	"testing"
	"time"
	"weak"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/gsignaltest"
	"github.com/one337/murmel/internal/ui/rowmenu"
)

// openPopovers are the popovers shown on the view: the editor's menu and,
// if it ever opened, GTK's own.
func openPopovers(e *Editor) []*gtk.Popover {
	var out []*gtk.Popover
	for c := e.View().FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if p, ok := c.(*gtk.Popover); ok && p.IsVisible() {
			out = append(out, p)
		} else if p, ok := c.(*gtk.PopoverMenu); ok && p.IsVisible() {
			out = append(out, &p.Popover)
		}
	}
	return out
}

// captureController is the view's controller of type T that comes before
// the view (capture phase) and matches ok.
func captureController[T coreglib.Objector](e *Editor, ok func(T) bool) (T, bool) {
	ctrls := e.View().ObserveControllers()
	for i := uint(0); i < ctrls.NItems(); i++ {
		c, is := ctrls.Item(i).Cast().(T)
		if !is || !ok(c) {
			continue
		}
		if ec, isEC := ctrls.Item(i).Cast().(gtk.EventControllerer); isEC &&
			gtk.BaseEventController(ec).PropagationPhase() == gtk.PhaseCapture {
			return c, true
		}
	}
	var zero T
	return zero, false
}

// menuShown waits until exactly one popover shows on the view, the
// editor's menu, and returns where it points.
func menuShown(t *testing.T, e *Editor) gdk.Rectangle {
	t.Helper()
	var at gdk.Rectangle
	deadline := time.Now().Add(2 * time.Second)
	for {
		var n int
		var menu bool
		onMain(func() {
			open := openPopovers(e)
			n = len(open)
			if n == 1 {
				_, menu = open[0].Cast().(*gtk.PopoverMenu)
				if r, ok := open[0].PointingTo(); ok {
					at = *r
				}
			}
		})
		if n == 1 && menu {
			return at
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d popovers on the view (want only the editor's menu)", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func closeMenus(e *Editor) {
	for _, p := range openPopovers(e) {
		p.Popdown()
	}
}

// The editor's menu opens, and GTK's never, on a right click and a long
// press at that point and with the Menu key and Shift+F10 at the text
// cursor.
func TestGTKContextMenuOpensEachWay(t *testing.T) {
	needGTK(t)
	e := shown(t, "<p>erste Zeile</p><p>zweite Zeile</p>")
	// Margins make the view's and the text's coordinates differ.
	onMain(func() {
		e.View().SetLeftMargin(20)
		e.View().SetTopMargin(12)
	})
	point := func(x, y int) func() gdk.Rectangle {
		return func() gdk.Rectangle { return gdk.NewRectangle(x, y, 1, 1) }
	}
	cursor := func() gdk.Rectangle {
		e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(15))
		return rowmenu.TextCursor(e.View())
	}
	ways := []struct {
		name string
		open func() bool
		want func() gdk.Rectangle
	}{
		{"right click", func() bool {
			g, ok := captureController(e, func(g *gtk.GestureClick) bool { return g.Button() == gdk.BUTTON_SECONDARY })
			if ok {
				g.Emit("pressed", 1, 30.0, 8.0)
			}
			return ok
		}, point(30, 8)},
		{"long press", func() bool {
			g, ok := captureController(e, func(g *gtk.GestureLongPress) bool { return g.TouchOnly() })
			if ok {
				g.Emit("pressed", 40.0, 9.0)
			}
			return ok
		}, point(40, 9)},
		{"Menu key", func() bool { return pressMenuKey(e, gdk.KEY_Menu, 0) }, cursor},
		{"Shift+F10", func() bool { return pressMenuKey(e, gdk.KEY_F10, gdk.ShiftMask) }, cursor},
	}
	for _, w := range ways {
		t.Run(w.name, func(t *testing.T) {
			var ok bool
			var want gdk.Rectangle
			onMain(func() {
				want = w.want()
				ok = w.open()
			})
			if !ok {
				t.Fatal("no controller before the view opens the menu this way")
			}
			at := menuShown(t, e)
			if at.X() != want.X() || at.Y() != want.Y() || at.Height() != want.Height() {
				t.Errorf("menu points at %d,%d (height %d), want %d,%d (height %d)",
					at.X(), at.Y(), at.Height(), want.X(), want.Y(), want.Height())
			}
			onMain(func() { closeMenus(e) })
		})
	}
}

// pressMenuKey presses a key through the view's key controllers that come
// before the view, reporting whether one took it.
func pressMenuKey(e *Editor, keyval uint, state gdk.ModifierType) bool {
	ctrls := e.View().ObserveControllers()
	for i := uint(0); i < ctrls.NItems(); i++ {
		k, ok := ctrls.Item(i).Cast().(*gtk.EventControllerKey)
		if ok && k.PropagationPhase() == gtk.PhaseCapture && gsignaltest.EmitKeyPressed(k, keyval, 0, uint(state)) {
			return true
		}
	}
	return false
}

// The Menu key opens the menu at the text cursor where the view shows it,
// also when the text is scrolled.
func TestGTKContextMenuAtTheShownCursor(t *testing.T) {
	needGTK(t)
	var e *Editor
	var win *gtk.Window
	onMain(func() {
		e = New(320)
		e.Load(Parse("<p>" + strings.Repeat("Zeile<br/>", 80) + "Ende</p>"))
		sw := gtk.NewScrolledWindow()
		sw.SetChild(e.View())
		win = gtk.NewWindow()
		win.SetDefaultSize(300, 200)
		win.SetChild(sw)
		win.Present()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	onMain(func() { cursorToEnd(e) })
	var y0 int
	deadline := time.Now().Add(2 * time.Second)
	for {
		var shown bool
		onMain(func() {
			e.View().ScrollMarkOnscreen(e.Buffer().GetInsert())
			r := e.View().IterLocation(e.Buffer().IterAtMark(e.Buffer().GetInsert()))
			v := e.View().VisibleRect()
			y0 = r.Y()
			shown = v.Y() > 0 && r.Y() >= v.Y() && r.Y()+r.Height() <= v.Y()+v.Height()
		})
		if shown {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the view did not scroll to the cursor")
		}
		time.Sleep(10 * time.Millisecond)
	}
	onMain(func() { pressMenuKey(e, gdk.KEY_Menu, 0) })
	at := menuShown(t, e)
	var h int
	onMain(func() {
		h = e.View().Height()
		closeMenus(e)
	})
	if at.Y() < 0 || at.Y()+at.Height() > h || at.Y() >= y0 {
		t.Errorf("menu points at y %d (height %d), want inside the shown view of height %d (the text's y is %d)", at.Y(), at.Height(), h, y0)
	}
}

// A right click outside the selection moves the cursor there, as GTK's
// menu does; inside it the selection stays.
func TestGTKContextMenuClickPlacesTheCursor(t *testing.T) {
	needGTK(t)
	e := shown(t, "<p>erste Zeile</p>")
	click := func(x, y float64) {
		g, _ := captureController(e, func(g *gtk.GestureClick) bool { return g.Button() == gdk.BUTTON_SECONDARY })
		g.Emit("pressed", 1, x, y)
	}
	var inside, outside [2]int
	onMain(func() {
		selectRange(e, 0, 5)
		r := e.View().IterLocation(e.Buffer().IterAtOffset(2))
		x, y := e.View().BufferToWindowCoords(gtk.TextWindowWidget, r.X(), r.Y())
		click(float64(x+1), float64(y+r.Height()/2))
		s, en, _ := e.Buffer().SelectionBounds()
		inside = [2]int{s.Offset(), en.Offset()}
		closeMenus(e)
		r = e.View().IterLocation(e.Buffer().IterAtOffset(8))
		x, y = e.View().BufferToWindowCoords(gtk.TextWindowWidget, r.X(), r.Y())
		click(float64(x+1), float64(y+r.Height()/2))
		s, en, _ = e.Buffer().SelectionBounds()
		outside = [2]int{s.Offset(), en.Offset()}
		closeMenus(e)
	})
	if inside != [2]int{0, 5} {
		t.Errorf("a click in the selection left %v selected, want 0–5", inside)
	}
	if outside[0] != outside[1] || outside[0] < 7 || outside[0] > 9 {
		t.Errorf("a click outside the selection left %v, want the cursor at the click (offset 8)", outside)
	}
}

// Each entry is available when GTK's would be, and does what it says.
func TestGTKContextMenuEntries(t *testing.T) {
	needGTK(t)
	e := shown(t, "<p>Hallo Welt</p>")
	enabled := func() map[string]bool {
		out := map[string]bool{}
		for name, a := range e.menuActions {
			out[name] = a.Enabled()
		}
		return out
	}
	open := func() map[string]bool {
		pressMenuKey(e, gdk.KEY_Menu, 0)
		m := enabled()
		closeMenus(e)
		return m
	}
	// choose picks an entry as the user does: in the menu just opened.
	choose := func(name string) {
		pressMenuKey(e, gdk.KEY_Menu, 0)
		if !e.View().ActivateAction(menuGroup+"."+name, nil) {
			t.Errorf("no action %s", name)
		}
		closeMenus(e)
	}
	want := func(what string, got map[string]bool, on ...string) {
		t.Helper()
		set := map[string]bool{}
		for _, n := range on {
			set[n] = true
		}
		for _, a := range menuActions() {
			if got[a.name] != set[a.name] {
				t.Errorf("%s: %s enabled %v, want %v", what, a.name, got[a.name], set[a.name])
			}
		}
	}
	onMain(func() {
		e.View().Clipboard().SetContent(nil)
		want("unchanged, no selection", open(), "select-all", "insert-emoji", "insert-link", "insert-table")
		selectRange(e, 0, 5)
		want("with a selection", open(), "cut", "copy", "delete", "select-all", "insert-emoji", "insert-link", "insert-table")

		choose("copy")
	})
	waitClipboard(t, e, "Hallo")
	onMain(func() {
		want("text in the clipboard", open(), "cut", "copy", "paste", "paste-plain", "delete", "select-all", "insert-emoji", "insert-link", "insert-table")
		cursorToEnd(e)
		choose("paste")
	})
	waitText(t, e, "Hallo WeltHallo")
	onMain(func() {
		want("after pasting", open(), "paste", "paste-plain", "select-all", "insert-emoji", "insert-link", "insert-table", "undo")
		choose("undo")
		if got := bufferText(e); got != "Hallo Welt" {
			t.Errorf("after Undo from the menu: %q", got)
		}
		want("after undo", open(), "paste", "paste-plain", "select-all", "insert-emoji", "insert-link", "insert-table", "redo")
		choose("redo")
		if got := bufferText(e); got != "Hallo WeltHallo" {
			t.Errorf("after Redo from the menu: %q", got)
		}
		choose("select-all")
		if s, en, ok := e.Buffer().SelectionBounds(); !ok || s.Offset() != 0 || en.Offset() != e.Buffer().CharCount() {
			t.Error("Select All selected not everything")
		}
		selectRange(e, 10, 15)
		choose("delete")
		if got := bufferText(e); got != "Hallo Welt" {
			t.Errorf("after Delete: %q", got)
		}
		selectRange(e, 5, 10)
		choose("cut")
	})
	waitText(t, e, "Hallo")
	waitClipboard(t, e, " Welt")
	onMain(func() {
		e.View().SetEditable(false)
		e.View().Clipboard().SetText("x")
		selectRange(e, 0, 2)
		want("not editable", open(), "copy", "select-all")
	})
}

// Every entry shows its shortcut in the menu's shortcut column, and each
// shortcut is one the editor or the view answers to.
func TestGTKContextMenuShowsShortcuts(t *testing.T) {
	needGTK(t)
	want := [][]struct{ action, accel string }{
		{{"cut", "<Control>x"}, {"copy", "<Control>c"}, {"paste", "<Control>v"},
			{"paste-plain", "<Shift><Control>v"}, {"delete", "Delete"}},
		{{"select-all", "<Control>a"}, {"insert-emoji", "<Control>period"}},
		{{"undo", "<Control>z"}, {"redo", "<Shift><Control>z"}},
		{{"insert-link", "<Control>k"}, {"edit-link", "<Control>k"}, {"remove-link", ""},
			{"heading", "<Shift><Control>h"}, {"list", "<Shift><Control>l"},
			{"numbers", "<Shift><Control>n"}, {"indent", "Tab"}, {"outdent", "<Shift>Tab"}, {"remove-format", "<Control>m"},
			{"insert-table", "<Shift><Control>t"}},
	}
	onMain(func() {
		model := menuModel(false)
		if n := model.NItems(); n != len(want) {
			t.Errorf("%d sections, want %d", n, len(want)) // on the main loop: no Fatal
			return
		}
		for i, items := range want {
			link := model.ItemLink(i, gio.MENU_LINK_SECTION)
			if link == nil || gio.BaseMenuModel(link).NItems() != len(items) {
				t.Errorf("section %d: not %d entries", i, len(items))
				continue
			}
			sec := gio.BaseMenuModel(link)
			for j, w := range items {
				action := sec.ItemAttributeValue(j, gio.MENU_ATTRIBUTE_ACTION, nil)
				accel := sec.ItemAttributeValue(j, "accel", nil)
				if action == nil || action.String() != menuGroup+"."+w.action {
					t.Errorf("section %d entry %d: action %v, want %s", i, j, action, w.action)
				}
				if w.accel == "" {
					if accel != nil {
						t.Errorf("%s: shortcut %v, want none", w.action, accel)
					}
					continue
				}
				if accel == nil || accel.String() != w.accel {
					t.Errorf("%s: shortcut %v, want %s", w.action, accel, w.accel)
					continue
				}
				key, mods, ok := gtk.AcceleratorParse(w.accel)
				if !ok || key == 0 {
					t.Errorf("%s: shortcut %s does not parse", w.action, w.accel)
					continue
				}
				// Paste without formatting, undo and redo are the editor's
				// own shortcuts, before the view; the others the view's.
				own := w.action == "paste-plain" || w.action == "undo" || w.action == "redo" ||
					w.action == "insert-link" || w.action == "edit-link" || w.action == "heading" || w.action == "list" || w.action == "numbers" || w.action == "remove-format" || w.action == "insert-table"
				if got := New(100).onKey(key, mods); got != own {
					t.Errorf("%s: the editor takes %s: %v, want %v", w.action, w.accel, got, own)
				}
			}
		}
	})
}

// Pasting without formatting puts in the clipboard's text alone: no bold,
// no italic and no link, also where the cursor is in bold text or a link,
// in place of the selection and as one step to undo. Paste, for
// comparison, keeps the formatting the text has in the clipboard.
func TestGTKPasteWithoutFormatting(t *testing.T) {
	needGTK(t)
	e := shown(t, `<p><b>fett</b> <a href="https://example.org/">link</a></p>`)
	link := "https://example.org/"
	onMain(func() {
		selectRange(e, 0, 9)
		e.View().Emit("copy-clipboard")
	})
	waitClipboard(t, e, "fett link")
	onMain(func() {
		cursorToEnd(e)
		e.View().Emit("paste-clipboard")
	})
	waitText(t, e, "fett linkfett link")
	wantLines(t, "after Paste", lines(t, e), []Line{{Runs: []Run{
		{Text: "fett", Format: Format{Bold: true}}, {Text: " "}, {Text: "link", Link: link}, {Text: "fett", Format: Format{Bold: true}}, {Text: " "}, {Text: "link", Link: link},
	}}})
	onMain(func() { e.Undo() })
	waitText(t, e, "fett link")
	onMain(func() {
		// Shift+Ctrl+V in the bold word: bold for typing.
		e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(4))
		pressKey(t, e, gdk.KEY_V, gdk.ControlMask|gdk.ShiftMask)
	})
	waitText(t, e, "fettfett link link")
	wantLines(t, "after pasting without formatting in the bold word", lines(t, e), []Line{{Runs: []Run{
		{Text: "fett", Format: Format{Bold: true}}, {Text: "fett link "}, {Text: "link", Link: link},
	}}})
	onMain(func() {
		// From the menu, inside the link.
		e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(16))
		pressMenuKey(e, gdk.KEY_Menu, 0)
		if !e.View().ActivateAction(menuGroup+".paste-plain", nil) {
			t.Error("no action paste-plain")
		}
		closeMenus(e)
	})
	waitText(t, e, "fettfett link lifett linknk")
	wantLines(t, "after pasting without formatting inside the link", lines(t, e), []Line{{Runs: []Run{
		{Text: "fett", Format: Format{Bold: true}}, {Text: "fett link "}, {Text: "li", Link: link},
		{Text: "fett link"}, {Text: "nk", Link: link},
	}}})
	before := lines(t, e)
	onMain(func() {
		// In place of a selection: one step back.
		selectRange(e, 0, 8)
		pressKey(t, e, gdk.KEY_V, gdk.ControlMask|gdk.ShiftMask)
	})
	waitText(t, e, "fett link link lifett linknk")
	onMain(func() {
		if !e.Undo() {
			t.Error("nothing to undo")
		}
	})
	wantLines(t, "after one undo", lines(t, e), before)
	onMain(func() {
		// Not editable: nothing.
		e.View().SetEditable(false)
		pressKey(t, e, gdk.KEY_V, gdk.ControlMask|gdk.ShiftMask)
	})
	onMain(func() {})
	waitText(t, e, "fettfett link lifett linknk")
}

// The menu shows every entry when it opens, first time and again, in a
// libadwaita window too (where a popover keeps the size it got on opening):
// as high as its content needs, so nothing is cut off and it does not
// scroll; also when the entries change between openings (on a link the
// menu has one entry more) in both directions.
func TestGTKContextMenuShowsEveryEntry(t *testing.T) {
	needGTK(t)
	var e *Editor
	var win *adw.Window
	onMain(func() {
		e = New(320)
		e.Load(Parse(`<p>erste <a href="https://example.org/">Link</a> Zeile</p>`))
		box := gtk.NewBox(gtk.OrientationVertical, 0)
		box.Append(e.View())
		win = adw.NewWindow()
		win.SetDefaultSize(400, 300)
		win.SetContent(box)
		win.Present()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	var heights []int
	for i, round := range []string{"text", "link", "text", "link", "link", "text"} {
		var ok bool
		onMain(func() {
			e.View().GrabFocus()
			off := 2 // in "erste"
			if round == "link" {
				off = 8 // in "Link"
			}
			e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(off))
			ok = pressMenuKey(e, gdk.KEY_Menu, 0)
			if got := e.menuActions["edit-link"].Enabled(); got != (round == "link") {
				t.Errorf("opening %d (%s): Edit Link offered %v", i+1, round, got)
			}
		})
		if !ok {
			t.Fatal("the Menu key opened nothing")
		}
		menuShown(t, e)
		frameAfter(openMenuOf(e))
		var height, need int
		onMain(func() {
			c := gtk.BaseWidget(openPopovers(e)[0].Child())
			height = c.Height()
			_, need, _, _ = c.Measure(gtk.OrientationVertical, -1)
		})
		if height < need {
			t.Errorf("opening %d (%s): menu content %d px high, its entries need %d px (cut off)", i+1, round, height, need)
		}
		heights = append(heights, height)
		onMain(func() { closeMenus(e) })
	}
	// One entry more on the link: the menu is higher there, and as high
	// as before each time it comes back.
	if len(heights) == 6 && (heights[1] <= heights[0] || heights[2] != heights[0] || heights[3] != heights[1] ||
		heights[4] != heights[1] || heights[5] != heights[0]) {
		t.Errorf("menu heights text/link/text/link/link/text %v: want higher on the link, the same for the same place", heights)
	}
}

// openMenuOf is the open menu on the view (menuShown checked there is one).
func openMenuOf(e *Editor) gtk.Widgetter {
	var w gtk.Widgetter
	onMain(func() { w = openPopovers(e)[0] })
	return w
}

// frameAfter waits until w has drawn a frame after this call, so that its
// size reflects everything queued before it.
func frameAfter(w gtk.Widgetter) {
	done := make(chan struct{})
	onMain(func() {
		gtk.BaseWidget(w).AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
			close(done)
			return false
		})
	})
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	onMain(func() {})
}

// The menu hangs on the view only while the view is realized: when the
// view's window goes, the menu leaves the view, so the view is not freed
// with a child it did not add.
func TestGTKContextMenuLeavesWithTheWindow(t *testing.T) {
	needGTK(t)
	var e *Editor
	var win *gtk.Window
	var menu *gtk.PopoverMenu
	onMain(func() {
		e = New(320)
		win = gtk.NewWindow()
		win.SetChild(e.View())
		win.Present()
	})
	onMain(func() {
		menu = e.menu
		if menu == nil || menu.Parent() == nil {
			t.Error("no menu on the realized view")
		}
		win.Destroy()
	})
	onMain(func() {
		if menu != nil && menu.Parent() != nil {
			t.Error("the menu still hangs on the view after its window went")
		}
	})
}

// menusOn are the popover menus attached to the view, open or not.
func menusOn(v *gtk.TextView) []*gtk.PopoverMenu {
	var out []*gtk.PopoverMenu
	for c := v.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if m, ok := c.(*gtk.PopoverMenu); ok {
			out = append(out, m)
		}
	}
	return out
}

// The menu leaves the view with the window also when nothing holds the
// editor any more: GTK would never finish freeing the view otherwise.
func TestGTKContextMenuLeavesWithoutTheEditor(t *testing.T) {
	needGTK(t)
	var ref weak.Pointer[Editor]
	var view *gtk.TextView
	var win *gtk.Window
	onMain(func() {
		e := New(320)
		ref, view = weak.Make(e), e.View()
		win = gtk.NewWindow()
		win.SetChild(view)
		win.Present()
	})
	deadline := time.Now().Add(30 * time.Second)
	for ref.Value() != nil {
		if time.Now().After(deadline) {
			t.Fatal("after 30 s the editor is still held")
		}
		runtime.GC()
		time.Sleep(10 * time.Millisecond)
		onMain(func() {})
	}
	onMain(func() {
		if n := len(menusOn(view)); n != 2 {
			t.Errorf("%d menus on the realized view, want 2", n)
		}
		win.Destroy()
		for _, m := range menusOn(view) {
			t.Error("the menu still hangs on the view after its window went")
			m.Unparent() // else the view's end never returns
		}
	})
}

// A view that is not realized has no menu and opens none; shown in another
// window it has its one menu again.
func TestGTKContextMenuOnlyWhileRealized(t *testing.T) {
	needGTK(t)
	var e *Editor
	var first, second *gtk.Window
	onMain(func() {
		e = New(320)
		pressMenuKey(e, gdk.KEY_Menu, 0)
		if n := len(menusOn(e.View())); n != 0 {
			t.Errorf("never shown: %d menus on the view after the Menu key, want none", n)
		}
		first, second = gtk.NewWindow(), gtk.NewWindow()
		first.SetChild(e.View())
		first.Present()
	})
	t.Cleanup(func() { onMain(func() { first.Destroy(); second.Destroy() }) })
	onMain(func() {
		first.SetChild(nil)
		pressMenuKey(e, gdk.KEY_Menu, 0)
		if n := len(menusOn(e.View())); n != 0 {
			t.Errorf("taken out of its window: %d menus on the view after the Menu key, want none", n)
		}
		second.SetChild(e.View())
		second.Present()
	})
	onMain(func() {
		if n := len(menusOn(e.View())); n != 2 {
			t.Errorf("in another window: %d menus on the view, want 2", n)
		}
		pressMenuKey(e, gdk.KEY_Menu, 0)
	})
	menuShown(t, e)
	onMain(func() { closeMenus(e) })
}
