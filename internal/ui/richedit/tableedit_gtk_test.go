package richedit

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/atspitest"
)

const (
	tableStart = `<table border="1" cellspacing="0" cellpadding="4">`
	emptyRow   = "<tr><td></td><td></td><td></td></tr>"
)

// inCell is the field in the open cell; without one the test fails and gets
// an editor of its own.
func inCell(t *testing.T, e *Editor) *Editor {
	t.Helper()
	if e.cell == nil {
		t.Error("no cell is open")
		return New(100)
	}
	return e.cell.ed
}

// wantCell checks which cell is open and that it has the focus: "" for
// none, with the focus in the text.
func wantCell(t *testing.T, what string, e *Editor, want string) {
	t.Helper()
	got := ""
	if p := e.place(); p != nil {
		got = fmt.Sprintf("%d,%d", p.row, p.column)
	}
	if got != want {
		t.Errorf("%s: cell %q is open, want %q", what, got, want)
	}
	if focus := e.active().view; !focus.IsFocus() {
		t.Errorf("%s: the focus is not in the text", what)
	}
}

func cellKey(t *testing.T, e *Editor, keyval uint, state gdk.ModifierType) {
	t.Helper()
	pressKey(t, inCell(t, e), keyval, state)
}

func cellType(t *testing.T, e *Editor, text string) { t.Helper(); typeText(inCell(t, e), text) }

// The button puts in three rows of three cells, the first a header, and
// goes into the first cell; what is typed there is in the table at once.
func TestGTKInsertTable(t *testing.T) {
	needGTK(t)
	for _, c := range []struct {
		name, in   string
		at         int
		start, end string
	}{
		{"empty", "", 0, "", ""},
		{"in a paragraph", "<p>ab</p><p>c</p>", 1, "<p>ab</p>", "<p>c</p>"},
		{"on an empty line", "<p>a</p><p><br/></p><p>c</p>", 2, "<p>a</p>", "<p>c</p>"},
		{"before a paragraph", "<p>a</p>", 0, "", "<p>a</p>"},
		{"behind an item", "<ul><li>a</li></ul>", 3, "<ul><li>a</li></ul>", ""},
	} {
		e := shown(t, c.in)
		onMain(func() {
			e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(c.at))
			e.TableButton().Emit("clicked")
			wantCell(t, c.name, e, "0,0")
			cellType(t, e, "Day")
			want := c.start + tableStart + "<tr><th>Day</th><th></th><th></th></tr>" + emptyRow + emptyRow + "</table>" + c.end
			if got := HTML(e.Lines()); got != want {
				t.Errorf("%s:\n%s, want\n%s", c.name, got, want)
			}
			if e.TableButton().Sensitive() {
				t.Errorf("%s: a table can be put into a cell", c.name)
			}
			e.Undo()
			e.Undo()
			if got, want := HTML(e.Lines()), HTML(Parse(c.in)); got != want {
				t.Errorf("%s: taken back %s, want %s", c.name, got, want)
			}
			if !e.view.IsFocus() || !e.TableButton().Sensitive() {
				t.Errorf("%s: taken back, the text does not have the focus", c.name)
			}
		})
	}
}

// Without formatting, in a locked field and without a cell there is no
// table to insert or to go into.
func TestGTKNoTableWhereNoneIsAllowed(t *testing.T) {
	needGTK(t)
	e := shown(t, fixedTable)
	onMain(func() {
		e.SetFormatting(false)
		e.InsertTable()
		pressKey(t, e, gdk.KEY_T, gdk.ControlMask|gdk.ShiftMask)
		e.SetFormatting(true)
		e.SetEditable(false)
		e.InsertTable()
		if e.enterTable(false) || e.cell != nil || e.TableButton().Sensitive() {
			t.Error("a locked table can be edited")
		}
		if got := e.HTML(); got != fixedTable {
			t.Errorf("changed to %s", got)
		}
		e.SetEditable(true)
		if !e.TableButton().Sensitive() || !e.enterTable(false) {
			t.Error("unlocked, the table cannot be edited")
		}
		e.SetEditable(false)
		if e.cell != nil {
			t.Error("locking leaves the cell open")
		}
	})
}

// The keys go from cell to cell as in a spreadsheet, and out of the table
// both ways.
func TestGTKTableKeys(t *testing.T) {
	needGTK(t)
	e := shown(t, "<p>a</p>"+fixedTable+"<p>b</p>")
	const tab, enter, esc = gdk.KEY_Tab, gdk.KEY_Return, gdk.KEY_Escape
	onMain(func() {
		e.view.GrabFocus()
		e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(2)) // before the table
		pressKey(t, e, tab, 0)
		wantCell(t, "Tab at the table", e, "0,0")
		for _, s := range []struct {
			key  uint
			mods gdk.ModifierType
			want string
		}{
			{tab, 0, "0,1"}, {enter, 0, "1,1"}, {enter, 0, "1,1"}, {gdk.KEY_KP_Enter, gdk.ControlMask, "1,1"},
			{gdk.KEY_ISO_Left_Tab, gdk.ShiftMask, "1,0"}, {tab, gdk.ShiftMask, "0,1"}, {tab, gdk.ShiftMask, "0,0"},
		} {
			cellKey(t, e, s.key, s.mods)
			wantCell(t, fmt.Sprintf("key %d", s.key), e, s.want)
		}
		cellKey(t, e, tab, gdk.ShiftMask)
		wantCell(t, "Shift+Tab in the first cell", e, "")
		at := func() int { return e.Buffer().IterAtMark(e.Buffer().GetInsert()).Offset() }
		if at() != 2 {
			t.Errorf("Shift+Tab goes to %d, want before the table", at())
		}
		if e.onKey(tab, gdk.ShiftMask) {
			t.Error("Shift+Tab before the table goes back into it")
		}
		pressKey(t, e, tab, 0)
		cellKey(t, e, esc, 0)
		wantCell(t, "Escape", e, "")
		if at() != 4 {
			t.Errorf("Escape goes to %d, want the line below the table", at())
		}
		if e.onKey(tab, 0) || e.onKey(enter, 0) {
			t.Error("below the table its keys still work")
		}
		e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(3)) // behind the table
		pressKey(t, e, tab, gdk.ShiftMask)
		wantCell(t, "Shift+Tab behind the table", e, "1,1")
		if got := e.HTML(); got != "<p>a</p>"+fixedTable+"<p>b</p>" || e.CanUndo() || e.Changed() {
			t.Errorf("moving about changed it: %s", got)
		}
		cellKey(t, e, tab, 0)
		wantCell(t, "Tab in the last cell", e, "2,0")
		cellType(t, e, "x")
		if want := `<tr><td>x</td><td></td></tr></table><p>b</p>`; !strings.HasSuffix(e.HTML(), want) {
			t.Errorf("a new row: %s", e.HTML())
		}
	})
}

// Escape from a table at the end makes the line to go on in.
func TestGTKEscapeBelowTheLastTable(t *testing.T) {
	needGTK(t)
	e := shown(t, fixedTable)
	onMain(func() {
		e.view.GrabFocus()
		pressKey(t, e, gdk.KEY_Tab, 0)
		cellKey(t, e, gdk.KEY_Escape, 0)
		if e.Changed() || e.CanUndo() {
			t.Error("leaving the table is a change")
		}
		if n := e.Buffer().IterAtMark(e.Buffer().GetInsert()).Line(); n != 1 {
			t.Errorf("Escape goes to line %d, want 1", n)
		}
		// Without the line below the table there is one again.
		end := e.Buffer().EndIter()
		start := end.Copy()
		start.BackwardChar()
		e.Buffer().Delete(start, end)
		if n := e.Buffer().LineCount(); n != 1 {
			t.Errorf("%d lines with only the table", n)
		}
		e.openCellAt(cellPlace{})
		cellKey(t, e, gdk.KEY_Escape, 0)
		if n := e.Buffer().IterAtMark(e.Buffer().GetInsert()).Line(); n != 1 {
			t.Errorf("Escape goes to line %d, want the new line 1", n)
		}
		typeText(e, "b")
		if got := HTML(e.Lines()); got != fixedTable+"<p>b</p>" {
			t.Errorf("typed below: %s", got)
		}
	})
}

// Shift+Enter and Alt+Enter start a new line in the cell.
func TestGTKLinesInACell(t *testing.T) {
	needGTK(t)
	e := shown(t, "<table><tr><td>a</td><td>b</td></tr></table>")
	onMain(func() {
		e.openCellAt(cellPlace{})
		cellKey(t, e, gdk.KEY_Return, gdk.AltMask)
		cellType(t, e, "x")
		if inCell(t, e).onKey(gdk.KEY_Return, gdk.ShiftMask) {
			t.Error("Shift+Enter does not reach the text")
		}
		if got := e.HTML(); got != "<table><tr><td>a<br/>x</td><td>b</td></tr></table>" {
			t.Errorf("%s", got)
		}
	})
}

// Bold and italic, the link and the image go into the cell; the buttons
// show the formatting at its cursor.
func TestGTKFormattingInACell(t *testing.T) {
	needGTK(t)
	e := shown(t, "<p><b>a</b></p><table><tr><td>one</td><td><i>two</i></td></tr></table>")
	onMain(func() {
		e.view.GrabFocus()
		e.openCellAt(cellPlace{line: 1})
		if e.BoldButton().Active() {
			t.Error("bold is on in a cell without")
		}
		if e.view.CursorVisible() || !inCell(t, e).view.CursorVisible() {
			t.Error("the cursor is not in the cell alone")
		}
		e.BoldButton().SetActive(true)
		wantCell(t, "after the button", e, "0,0")
		cellType(t, e, "x")
		pressKey(t, inCell(t, e), gdk.KEY_i, gdk.ControlMask)
		if !e.BoldButton().Active() || !e.ItalicButton().Active() {
			t.Error("the buttons do not show the formatting typed next")
		}
		cellType(t, e, "y")
		buttonNamed(e, "Underline (Ctrl+U)").Emit("clicked")
		cellType(t, e, "z")
		cellKey(t, e, gdk.KEY_Tab, 0)
		if e.BoldButton().Active() || !e.ItalicButton().Active() {
			t.Error("the buttons do not follow into the next cell")
		}
		want := "<p><b>a</b></p><table><tr><td>one<b>x</b><b><i>y</i></b><b><i><u>z</u></i></b></td><td><i>two</i></td></tr></table>"
		if got := e.HTML(); got != want {
			t.Errorf("%s, want %s", got, want)
		}
		cellKey(t, e, gdk.KEY_Escape, 0)
		if !e.view.CursorVisible() {
			t.Error("no cursor out of the table")
		}
		e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(1))
		if !e.BoldButton().Active() || e.ItalicButton().Active() {
			t.Error("the buttons do not follow out of the table")
		}
		e.openCellAt(cellPlace{line: 1, column: 1})
		if !e.InsertImageAtCursor(pngFile(t)) || !strings.Contains(e.HTML(), `<i>two</i></p><img src="data:image/png`) {
			t.Errorf("the image is not in the cell: %s", e.HTML())
		}
	})
}

// Undo goes back step by step in a cell; a cell left is one step, and undo
// and redo open the cell they change. A cell left as it was is no step.
func TestGTKUndoInATable(t *testing.T) {
	needGTK(t)
	const in = "<p>a</p><table><tr><td>one</td><td>two</td></tr></table>"
	with := func(one, two string) string {
		return "<p>a</p><table><tr><td>" + one + "</td><td>" + two + "</td></tr></table>"
	}
	e := shown(t, in)
	clock := withClock(e)
	onMain(func() {
		e.view.GrabFocus()
		check := func(what, want, cell string) {
			t.Helper()
			if got := e.HTML(); got != want {
				t.Errorf("%s: %s, want %s", what, got, want)
			}
			wantCell(t, what, e, cell)
		}
		undo := func() { t.Helper(); pressKey(t, e.active(), gdk.KEY_z, gdk.ControlMask) }
		redo := func() { t.Helper(); pressKey(t, e.active(), gdk.KEY_y, gdk.ControlMask) }
		e.openCellAt(cellPlace{line: 1})
		cellType(t, e, "1")
		clock.pass(2 * groupPause)
		cellType(t, e, "2")
		check("typed", with("one12", "two"), "0,0")
		undo()
		check("one step back", with("one1", "two"), "0,0")
		redo()
		cellKey(t, e, gdk.KEY_Tab, 0)
		cellType(t, e, "3")
		check("the next cell", with("one12", "two3"), "0,1")
		undo()
		check("back in the next cell", with("one12", "two"), "0,1")
		undo()
		check("back over the cell left", in, "0,0")
		if e.Changed() || e.CanUndo() {
			t.Errorf("all taken back, it still counts as changed: %v, %d steps, %v", e.Changed(), len(e.hist.undo), e.cell.ed.CanUndo())
		}
		redo()
		check("redone", with("one12", "two"), "0,0")
		cellKey(t, e, gdk.KEY_Tab, 0)
		cellType(t, e, "4")
		keyBackspace(inCell(t, e))
		cellKey(t, e, gdk.KEY_Escape, 0)
		check("a cell left as it was", with("one12", "two"), "")
		undo()
		check("is no step", in, "0,0")
	})
}

// The context menu's entries for rows and columns are one step each and
// stay at the cell; the last row takes the table along.
func TestGTKTableMenuActions(t *testing.T) {
	needGTK(t)
	const start = "<table><tr><th>A</th><th>B</th></tr>"
	e := shown(t, "<p>a</p>"+start+"<tr><td>1</td><td>2</td></tr></table><p>b</p>")
	onMain(func() {
		e.view.GrabFocus()
		run := func(name, want, cell string) {
			t.Helper()
			before := e.HTML()
			if !inCell(t, e).view.ActivateAction(menuGroup+"."+name, nil) {
				t.Errorf("no action %s", name)
			}
			if got := e.HTML(); got != "<p>a</p>"+want+"<p>b</p>" {
				t.Errorf("%s: %s", name, got)
			}
			wantCell(t, name, e, cell)
			e.Undo()
			if got := e.HTML(); got != before {
				t.Errorf("%s taken back: %s, want %s", name, got, before)
			}
			wantCell(t, name+" taken back", e, "1,0")
		}
		e.openCellAt(cellPlace{line: 1, row: 1})
		const row, empty = "<tr><td>1</td><td>2</td></tr>", "<tr><td></td><td></td></tr>"
		run("row-above", start+empty+row+"</table>", "1,0")
		run("row-below", start+row+empty+"</table>", "2,0")
		run("column-before", "<table><tr><th></th><th>A</th><th>B</th></tr><tr><td></td><td>1</td><td>2</td></tr></table>", "1,0")
		run("column-after", "<table><tr><th>A</th><th></th><th>B</th></tr><tr><td>1</td><td></td><td>2</td></tr></table>", "1,1")
		run("delete-row", start+"</table>", "0,0")
		run("delete-column", "<table><tr><th>B</th></tr><tr><td>2</td></tr></table>", "1,0")
		run("delete-table", "", "")
		inCell(t, e).view.ActivateAction(menuGroup+".delete-row", nil)
		inCell(t, e).view.ActivateAction(menuGroup+".delete-row", nil)
		if got := e.HTML(); got != "<p>a</p><p>b</p>" {
			t.Errorf("without its last row: %s", got)
		}
	})
}

// Only the cell that is changed is written anew, and formatting the editor
// does not know stays where the text is not changed.
func TestGTKCellKeepsTheRest(t *testing.T) {
	needGTK(t)
	const in = `<table width="90%"><tr><td bgcolor="#eee"><p style="font-family:Serif">x</p><p><font face="Serif">y</font></p></td><td>` + "\n  a\n  b </td></tr></table>"
	e := shown(t, in)
	onMain(func() {
		e.openCellAt(cellPlace{})
		cellType(t, e, "z")
		want := strings.Replace(in, `<p><font face="Serif">y</font></p>`, "<p>yz</p>", 1)
		if got := e.HTML(); got != want {
			t.Errorf("%s, want %s", got, want)
		}
		cellKey(t, e, gdk.KEY_Tab, 0)
		if got := bufferText(inCell(t, e)); got != "a b" {
			t.Errorf("the second cell shows %q", got)
		}
		if got := e.HTML(); got != want {
			t.Errorf("going into a cell changed it: %s", got)
		}
		cellType(t, e, "z")
		if got := e.HTML(); got == want {
			t.Error("typing did not change it")
		}
		in := inCell(t, e)
		end := in.buffer.EndIter()
		start := end.Copy()
		start.BackwardChar()
		in.buffer.Delete(start, end)
		in.Undo()
		in.Undo()
		if got := e.HTML(); got != want {
			t.Errorf("taken back it is %s", got)
		}
	})
}

// The open cell has the size of what it shows, also with a line that has
// just begun, and the table keeps its size when it closes.
func TestGTKCellSize(t *testing.T) {
	needGTK(t)
	var e *Editor
	onMain(func() {
		e = New(320)
		e.LoadHTML("<p>a</p><table><tr><td>one</td><td>two</td><td></td></tr></table>")
		scroll := gtk.NewScrolledWindow()
		scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
		scroll.SetChild(e.View())
		win := gtk.NewWindow()
		win.SetDefaultSize(360, 300)
		win.SetChild(scroll)
		win.Present()
		t.Cleanup(func() { onMain(win.Destroy) })
	})
	// size waits until the table and the field in it have settled.
	size := func(what string) (w, h int) {
		t.Helper()
		same, last := 0, [2]int{}
		waitOnMain(t, what, func() bool {
			grid := e.tables[0].view.Grid
			now := [2]int{grid.Width(), grid.Height()}
			if now != last || now[0] == 0 {
				same, last = 0, now
				return false
			}
			same++
			return same > 10
		})
		onMain(func() {
			if box := e.tables[0].box; box.Height() < last[1] {
				t.Errorf("%s: a table of %d px has %d px", what, last[1], box.Height())
			}
			if c := e.cell; c != nil {
				v := c.ed.view
				cursor, _ := v.CursorLocations(nil)
				_, y := v.BufferToWindowCoords(gtk.TextWindowWidget, cursor.X(), cursor.Y())
				if y < 0 || y+cursor.Height() > v.Height() {
					t.Errorf("%s: the cursor at %d to %d is outside of the field of %d px", what, y, y+cursor.Height(), v.Height())
				}
			}
		})
		return last[0], last[1]
	}
	w0, h0 := size("closed")
	onMain(func() { e.openCellAt(cellPlace{line: 1, column: 1}) })
	if w, h := size("open"); w != w0 || h != h0 {
		t.Errorf("open it is %d×%d, closed %d×%d", w, h, w0, h0)
	}
	for range 12 {
		onMain(func() { cellType(t, e, " x") })
		if _, h := size("a little longer"); h != h0 {
			t.Errorf("%d px high with a little more text in one line, %d before", h, h0)
		}
	}
	onMain(func() { cellType(t, e, " and a lot more that needs its room") })
	w1, h1 := size("longer")
	if w1 <= w0 {
		t.Errorf("%d px wide with more text, %d before", w1, w0)
	}
	onMain(func() { cellKey(t, e, gdk.KEY_Tab, 0) })
	if w, h := size("the next cell"); w != w1 || h != h1 {
		t.Errorf("left it is %d×%d, open %d×%d", w, h, w1, h1)
	}
	onMain(func() { cellKey(t, e, gdk.KEY_Return, gdk.AltMask); cellKey(t, e, gdk.KEY_Return, gdk.AltMask) })
	size("a new line")
	onMain(func() {
		for range 30 {
			cellKey(t, e, gdk.KEY_Tab, 0)
		}
		if _, h, _, _ := e.tables[0].view.Grid.Measure(gtk.OrientationVertical, -1); h <= 300 {
			t.Errorf("%d px for all rows, want more than the window", h)
		}
	})
	size("many rows")
	scrolled := func(what string) {
		t.Helper()
		waitOnMain(t, what, func() bool {
			v := e.cell.ed.view
			r, ok := v.ComputeBounds(e.view)
			return ok && r.Y() >= 0 && r.Y()+r.Height() <= float32(e.view.Height())
		})
	}
	scrolled("the text to scroll to the last cell")
	onMain(func() { e.openCellAt(cellPlace{line: 1}) })
	scrolled("the text to scroll to the first cell")
	onMain(func() { e.openCellAt(cellPlace{line: 1, row: 8}) })
	scrolled("the text to scroll to a cell in between")
	onMain(func() {
		e.openCellAt(cellPlace{line: 1})
		for range 11 {
			cellKey(t, e, gdk.KEY_Return, 0)
		}
	})
	scrolled("the text to scroll to a cell further down")
	// In a cell higher than the window the line written in stays in view.
	cursorShown := func(what string) {
		t.Helper()
		waitOnMain(t, what, func() bool {
			v := e.cell.ed.view
			c, _ := v.CursorLocations(nil)
			x, y := v.BufferToWindowCoords(gtk.TextWindowWidget, c.X(), c.Y())
			p, ok := v.ComputePoint(e.view, graphene.NewPointAlloc().Init(float32(x), float32(y)))
			return ok && v.Height() > 400 && p.Y() >= 0 && p.Y()+float32(c.Height()) <= float32(e.view.Height())
		})
	}
	onMain(func() {
		for range 30 {
			cellKey(t, e, gdk.KEY_Return, gdk.AltMask)
		}
	})
	cursorShown("the text to scroll to the new line")
	onMain(func() {
		b := e.cell.ed.buffer
		b.PlaceCursor(b.StartIter())
		cellType(t, e, "x")
	})
	cursorShown("the text to scroll back to the first line")
}

// A click opens the cell it is on; a right click there opens the menu with
// the entries for the table.
func TestGTKClickOpensTheCell(t *testing.T) {
	needGTK(t)
	e := shown(t, "<p>a</p><table><tr><td>one</td><td>two words</td></tr></table>")
	waitOnMain(t, "the table", func() bool { return e.tables[0].view.Grid.Width() > 0 })
	onMain(func() {
		grid := e.tables[0].view.Grid
		ctrls := grid.ObserveControllers()
		click := func(i int) {
			r, _ := e.tables[0].view.Cells[i].ComputeBounds(grid)
			for j := uint(0); j < ctrls.NItems(); j++ {
				if g, ok := ctrls.Item(j).Cast().(*gtk.GestureClick); ok {
					g.Emit("pressed", 1, float64(r.X()+1), float64(r.Y()+5))
				}
			}
		}
		click(1)
		wantCell(t, "a click", e, "0,1")
	})
	waitOnMain(t, "the cursor at the click", func() bool {
		b := e.cell.ed.buffer
		return b.IterAtMark(b.GetInsert()).Offset() == 0
	})
	onMain(func() {
		r, _ := e.tables[0].view.Cells[0].ComputeBounds(e.view)
		g, _ := captureController(e, func(g *gtk.GestureClick) bool { return g.Button() == gdk.BUTTON_SECONDARY })
		g.Emit("pressed", 1, float64(r.X()+2), float64(r.Y()+5))
		if p := e.place(); p == nil || p.column != 0 {
			t.Errorf("a right click opens the cell %v", p)
		}
	})
	// The menu of the text and the one of a cell are on the text; closing it
	// gives the focus back to the cell.
	tableMenu := func(what string) {
		t.Helper()
		menuShown(t, e)
		onMain(func() {
			if !e.cellMenu.IsVisible() {
				t.Errorf("%s: the menu is not the one for a cell", what)
			}
			closeMenus(e)
		})
		waitOnMain(t, what+": the focus in the cell", func() bool { return !e.menuInCell && e.cell != nil && e.cell.ed.view.IsFocus() })
	}
	tableMenu("a right click")
	onMain(func() {
		in := inCell(t, e)
		in.buffer.SelectRange(in.buffer.StartIter(), in.buffer.EndIter())
		r, _ := in.view.ComputeBounds(e.view)
		g, _ := captureController(e, func(g *gtk.GestureClick) bool { return g.Button() == gdk.BUTTON_SECONDARY })
		g.Emit("pressed", 1, float64(r.X()+2), float64(r.Y()+5))
		if !in.buffer.HasSelection() || !e.menuActions["cut"].Enabled() {
			t.Error("the menu does not act on what is selected in the cell")
		}
		if n := len(menusOn(in.view)); n != 0 {
			t.Errorf("%d menus on the field in the cell, want none", n)
		}
		e.view.ActivateAction(menuGroup+".delete", nil)
		if got := e.HTML(); got != "<p>a</p><table><tr><td></td><td>two words</td></tr></table>" {
			t.Errorf("deleted with the menu: %s", got)
		}
	})
	tableMenu("a right click in the open cell")
	onMain(func() { pressKey(t, e, gdk.KEY_F10, gdk.ShiftMask) })
	tableMenu("Shift+F10")
	// Beside the table the menu is for the text, also while a cell is open.
	onMain(func() {
		g, _ := captureController(e, func(g *gtk.GestureClick) bool { return g.Button() == gdk.BUTTON_SECONDARY })
		g.Emit("pressed", 1, 2.0, 5.0)
	})
	menuShown(t, e)
	onMain(func() {
		if e.cell != nil || !e.menu.IsVisible() {
			t.Error("a right click on the text opens the menu for the cell")
		}
		e.view.ActivateAction(menuGroup+".select-all", nil)
		if !e.buffer.HasSelection() {
			t.Error("the menu does not act on the text")
		}
		closeMenus(e)
	})
}

// The cell stays open while a button or a dialog has the focus, and closes
// when the text around it gets it.
func TestGTKCellClosesWithTheFocusInTheText(t *testing.T) {
	needGTK(t)
	e := shown(t, "<p>a</p>"+fixedTable)
	onMain(func() {
		e.openCellAt(cellPlace{line: 1})
		e.BoldButton().GrabFocus()
		if e.cell == nil {
			t.Error("the focus on a button closes the cell")
		}
		if e.Focus(); e.cell == nil || !e.cell.ed.view.IsFocus() {
			t.Error("the focus does not come back into the cell")
		}
		e.view.GrabFocus()
		if e.cell != nil {
			t.Error("the focus in the text leaves the cell open")
		}
	})
}

// A table inside a cell cannot be edited, but stays.
func TestGTKTableInACell(t *testing.T) {
	needGTK(t)
	const inner = "<table><tr><td>x</td><td>y</td></tr></table>"
	e := shown(t, "<table><tr><td>a"+inner+"</td><td>b</td></tr></table>")
	onMain(func() {
		e.openCellAt(cellPlace{})
		in := inCell(t, e)
		in.TableButton().Emit("clicked")
		if len(in.tables) != 0 || in.cell != nil {
			t.Error("the inner table can be edited")
		}
		in.buffer.PlaceCursor(in.buffer.IterAtOffset(1))
		typeText(in, "z")
		if got := e.HTML(); got != "<table><tr><td><p>az</p>"+inner+"</td><td>b</td></tr></table>" {
			t.Errorf("%s", got)
		}
	})
}

// The fields of the cells go with them: the ones left before the editor
// goes, the open one with it.
func TestGTKCellsAreFreed(t *testing.T) {
	needGTK(t)
	var ref weak.Pointer[Editor]
	var cells []weak.Pointer[Editor]
	var views atomic.Int32
	const opened = 4
	wait := func(what string, ok func() bool) {
		t.Helper()
		for start := time.Now(); !ok(); {
			if time.Since(start) >= 30*time.Second {
				t.Fatalf("after 30 s: %s", what)
			}
			runtime.GC()
			time.Sleep(20 * time.Millisecond)
			onMain(func() {})
		}
	}
	var win *gtk.Window
	var owner *Editor // whoever shows an editor holds it
	onMain(func() {
		e := New(320)
		owner = e
		e.LoadHTML("<p>a</p>" + fixedTable)
		win = gtk.NewWindow()
		win.SetChild(e.View())
		win.Present()
		e.openCellAt(cellPlace{line: 1})
		for i := range opened {
			ed := inCell(t, e)
			cells = append(cells, weak.Make(ed))
			coreglib.WeakRefObject(ed.View(), func() { views.Add(1) })
			typeText(ed, "x")
			if i < opened-1 {
				cellKey(t, e, gdk.KEY_Tab, 0)
			}
		}
		ref = weak.Make(e)
	})
	wait("the cells left are still held", func() bool {
		return !slices.ContainsFunc(cells[:opened-1], func(c weak.Pointer[Editor]) bool { return c.Value() != nil }) && views.Load() == opened-1
	})
	if owner.cell == nil || cells[opened-1].Value() != owner.cell.ed {
		t.Error("the open cell is gone while it is shown")
	}
	onMain(func() { win.Destroy(); win, owner = nil, nil })
	wait("the editor or the open cell is still held", func() bool {
		return ref.Value() == nil && cells[opened-1].Value() == nil && views.Load() == opened
	})
}

// Over AT-SPI the field in a cell is named after its column and place, and
// what the cell shows below it is hidden. Coming into the table screen
// readers hear how to get around.
func TestGTKCellOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKCellOverATSPI") {
		return
	}
	e := shown(t, fixedTable)
	root := atspitest.Root(t)
	said := root.Announcements(t)
	find := func(name string) []atspitest.Node {
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if n := root.Find("text box", name); len(n) > 0 {
				return n
			}
		}
		return nil
	}
	onMain(func() {
		e.view.GrabFocus()
		pressKey(t, e, gdk.KEY_Tab, 0)
	})
	if len(find("Row 1, column 1")) != 1 {
		t.Error("the first cell has no name")
	}
	onMain(func() { cellKey(t, e, gdk.KEY_Tab, 0); cellKey(t, e, gdk.KEY_Return, 0) })
	if len(find("Time, Row 2, column 2")) != 1 {
		t.Error("the cell is not named after its column")
	}
	if n := root.Find("label", "eight"); len(n) != 0 {
		t.Error("the text below the field can be read as well")
	}
	if got, want := said(), []string{"Tab goes to the next cell, Escape leaves the table."}; !slices.Equal(got, want) {
		t.Errorf("said %q, want %q", got, want)
	}
	if !slices.Contains([]string{"group", "panel", "grouping"}, root.Find("", "Table with 2 rows and 2 columns")[0].Role()) {
		t.Errorf("the table has the role %q", root.Find("", "Table with 2 rows and 2 columns")[0].Role())
	}
}

// A cell whose one paragraph says how much space is around it keeps that
// when it is written over: in clients built on Qt it would stand higher than
// its neighbours.
func TestGTKChangedCellKeepsItsMargins(t *testing.T) {
	needGTK(t)
	const html = `<table border="1"><tr><td><p style="margin-bottom:12px; margin-top:12px">a1</p></td><td>b1</td></tr></table>`
	e := shown(t, html)
	onMain(func() {
		for i, want := range []string{strings.Replace(html, "a1", "x", 1), strings.Replace(strings.Replace(html, "a1", "x", 1), "b1", "x", 1)} {
			e.openCellAt(cellPlace{column: i})
			ed := inCell(t, e)
			ed.buffer.BeginUserAction()
			ed.buffer.SelectRange(ed.buffer.StartIter(), ed.buffer.EndIter())
			ed.buffer.DeleteSelection(true, true)
			ed.buffer.InsertInteractiveAtCursor("x", true)
			ed.buffer.EndUserAction()
			if got := e.HTML(); got != want {
				t.Errorf("cell %d:\n got %s\nwant %s", i, got, want)
			}
		}
	})
}
