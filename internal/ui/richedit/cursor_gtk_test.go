package richedit

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/clicktest"
	"github.com/one337/murmel/internal/ui/rendertest"
)

// The cursor is drawn where the user writes, and only there: in the text
// around tables, also after a cell was open, or in the open cell.
func TestGTKCursorIsDrawnBesideTables(t *testing.T) {
	needGTK(t)
	const table = "<table><tr><td>a</td><td>b</td></tr></table>"
	const (
		tab, up, backspace, del, menuKey = 23, 111, 22, 119, 135
		escape, down                     = clicktest.KeyEscape, clicktest.KeyDown
	)
	press := func(keys ...byte) func(*testing.T, *Editor) {
		return func(t *testing.T, _ *Editor) {
			if err := clicktest.Press(keys...); err != nil {
				t.Fatal(err)
			}
		}
	}
	key := func(keyval uint, state gdk.ModifierType) func(*testing.T, *Editor) {
		return func(t *testing.T, e *Editor) { onMain(func() { pressKey(t, e.active(), keyval, state) }) }
	}
	at := func(line int) func(*testing.T, *Editor) {
		return func(_ *testing.T, e *Editor) {
			onMain(func() { it, _ := e.buffer.IterAtLine(line); e.buffer.PlaceCursor(it) })
		}
	}
	clickLine := func(line int) func(*testing.T, *Editor) {
		return func(t *testing.T, e *Editor) {
			var x, y int
			onMain(func() {
				it, _ := e.buffer.IterAtLine(line)
				r := e.view.IterLocation(it)
				x, y = e.view.BufferToWindowCoords(gtk.TextWindowWidget, r.X(), r.Y()+r.Height()/2)
				wx, wy, _ := clicktest.Center(e.view)
				x, y = wx-e.view.Width()/2+x+1, wy-e.view.Height()/2+y
			})
			if err := clicktest.Click(x, y); err != nil {
				t.Fatal(err)
			}
		}
	}
	clickCell := func(i int) func(*testing.T, *Editor) {
		return func(t *testing.T, e *Editor) {
			var x, y int
			waitOnMain(t, "the place of the cell", func() (ok bool) {
				// The text gets room for the table a moment after it is there.
				s := e.tables[0]
				b, shown := s.box.ComputeBounds(e.view)
				x, y, ok = clicktest.Center(cellBox(s.view.Cells[i]))
				return ok && shown && int(b.Y()+b.Height()) <= e.view.Height()
			})
			if err := clicktest.Click(x, y); err != nil {
				t.Fatal(err)
			}
		}
	}
	otherWindow := func(t *testing.T, e *Editor) {
		var w *gtk.Window
		onMain(func() { w = gtk.NewWindow(); w.SetDefaultSize(50, 50); w.SetChild(gtk.NewButton()); w.Present() })
		waitOnMain(t, "the focus in the other window", func() bool { return w.IsActive() && !e.active().view.HasFocus() })
		onMain(func() {
			if rendertest.Cursor(e.view) {
				t.Error("the cursor is drawn without the focus")
			}
		})
		// X gives the focus only for the time of an input later than the
		// last change of it.
		if err := clicktest.Press(50); err != nil { // Shift
			t.Fatal(err)
		}
		first := func() *gtk.Window { return e.view.Root().Cast().(*gtk.Window) }
		waitOnMain(t, "the focus back", func() bool {
			if !first().IsActive() {
				first().Present()
			}
			return first().IsActive()
		})
		onMain(w.Destroy)
	}
	// The menu gives the focus to the text first, which hands it on.
	menu := func(t *testing.T, e *Editor) {
		press(menuKey)(t, e)
		waitOnMain(t, "the menu", func() bool { return e.menuInCell && !e.active().view.HasFocus() })
		press(clicktest.KeyEscape)(t, e)
		waitOnMain(t, "the menu to go", func() bool { return !e.menuInCell })
	}
	type step struct {
		what string
		do   func(*testing.T, *Editor)
		cell bool // a cell is open after it
	}
	for _, c := range []struct {
		name, html string
		steps      []step
	}{
		{"loaded", "<p>v</p>" + table + table + "<p>n</p>", []step{
			{"before", at(0), false}, {"behind", at(3), false},
		}},
		{"a cell and Escape", "<p>v</p>" + table + "<p>n</p>", []step{
			{"Tab goes in", func(t *testing.T, e *Editor) { at(1)(t, e); press(tab)(t, e) }, true},
			{"Tab in the table", press(tab), true},
			{"Escape", press(escape), false},
			{"before", press(up, up), false},
			{"behind", press(down, down), false},
		}},
		{"between tables", table + "<p>m</p>" + table + "<p>n</p>", []step{
			{"click into a cell", clickCell(1), true},
			{"the context menu", menu, true},
			{"click between", clickLine(1), false},
			{"into it again", clickCell(0), true},
			{"Shift+Tab out", key(gdk.KEY_ISO_Left_Tab, gdk.ShiftMask), false},
			{"click behind", clickLine(3), false},
		}},
		{"inserted", "<p>v</p><p>n</p>", []step{
			{"insert", func(_ *testing.T, e *Editor) {
				onMain(func() { at0, _ := e.buffer.IterAtLine(0); e.buffer.PlaceCursor(at0); e.InsertTable() })
			}, true},
			{"Escape", press(escape), false},
			{"Backspace twice", press(backspace, backspace), false},
			{"undo", key(gdk.KEY_z, gdk.ControlMask), false},
			{"undo again", key(gdk.KEY_z, gdk.ControlMask), false},
		}},
		{"deleted", "<p>v</p>" + table + "<p>n</p>", []step{
			{"click into a cell", clickCell(0), true},
			{"Escape", press(escape), false},
			{"Delete", press(up, del), false},
		}},
		{"delete-table", "<p>v</p>" + table + "<p>n</p>", []step{
			{"click into a cell", clickCell(0), true},
			{"the menu's entry", func(_ *testing.T, e *Editor) {
				onMain(func() { inCell(t, e).view.ActivateAction(menuGroup+".delete-table", nil) })
			}, false},
		}},
		{"windows", "<p>v</p>" + table + "<p>n</p>", []step{
			{"another window and back", otherWindow, false},
			{"click into a cell", clickCell(0), true},
			{"from a cell", otherWindow, true},
			{"Escape", press(escape), false},
			{"and back again", otherWindow, false},
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := shown(t, c.html)
			onMain(func() {
				settings := gtk.SettingsGetDefault()
				settings.SetObjectProperty("gtk-cursor-blink", false)
				e.view.Root().Cast().(*gtk.Window).SetFocusVisible(true)
				e.view.GrabFocus()
			})
			t.Cleanup(func() { onMain(func() { gtk.SettingsGetDefault().ResetProperty("gtk-cursor-blink") }) })
			waitOnMain(t, "the focus in the text", func() bool { return e.view.HasFocus() && e.view.Height() > 0 })
			for _, s := range c.steps {
				s.do(t, e)
				waitOnMain(t, s.what+": the focus where the user writes", func() bool {
					return (e.cell != nil) == s.cell && e.active().view.HasFocus() && e.active().view.Height() > 0
				})
				seen := false
				for end := time.Now().Add(time.Second); !seen && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
					onMain(func() { seen = rendertest.Cursor(e.active().view) })
				}
				if !seen {
					t.Errorf("%s: no cursor is drawn", s.what)
				}
				onMain(func() {
					if e.cell != nil && rendertest.Cursor(e.view) {
						t.Errorf("%s: the text around the cell draws a cursor too", s.what)
					}
				})
			}
		})
	}
}
