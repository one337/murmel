package richedit

import (
	"strings"
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
)

// offer puts html and text on the clipboard, as another program does.
func offer(e *Editor, html, text string) {
	e.view.Clipboard().SetContent(gdk.NewContentProviderUnion([]*gdk.ContentProvider{
		gdk.NewContentProviderForBytes(htmlType, glib.NewBytes([]byte(html))),
		gdk.NewContentProviderForValue(coreglib.NewValue(text)),
	}))
}

// A table from a spreadsheet or a browser is pasted as a table, with the
// text around it, as one step; without a table the text is pasted.
func TestGTKPasteTableFromOthers(t *testing.T) {
	needGTK(t)
	const text = "Day\tPlayers\nFriday\t12"
	big := "<table>" + strings.Repeat("<tr>"+strings.Repeat("<td>x</td>", 60)+"</tr>", 2) + "</table>"
	for _, c := range []struct{ name, in, html, want string }{
		{"empty", "", calcHTML, calcTable},
		{"in a paragraph", "<p>ab</p>", calcHTML, "<p>a</p>" + calcTable + "<p>b</p>"},
		{"with text", "<p>ab</p>", firefoxHTML, "<p>aBefore the table</p>" + firefoxOut + "<p>After the tableb</p>"},
		{"no table", "<p>ab</p>", "<p><b>Day</b> Players</p>", "<p>aDay\tPlayers</p><p>Friday\t12b</p>"},
		{"one cell", "<p>ab</p>", "<table><tr><td>Day</td></tr></table>", "<p>aDay\tPlayers</p><p>Friday\t12b</p>"},
		{"too large", "<p>ab</p>", big, "<p>aDay\tPlayers</p><p>Friday\t12b</p>"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := shown(t, c.in)
			before := ""
			onMain(func() {
				before = e.HTML()
				offer(e, c.html, text)
				e.buffer.PlaceCursor(e.buffer.IterAtOffset(min(1, e.buffer.CharCount())))
			})
			pasteIn(t, e, c.want)
			onMain(func() {
				e.Undo()
				if got := e.HTML(); got != before || e.CanUndo() {
					t.Errorf("taken back it is %s, want %s", got, before)
				}
			})
		})
	}
}

// The table takes the place of what is selected.
func TestGTKPasteTableOverASelection(t *testing.T) {
	needGTK(t)
	e := shown(t, "<p>abc</p>")
	onMain(func() {
		offer(e, calcHTML, "x")
		e.buffer.SelectRange(e.buffer.IterAtOffset(1), e.buffer.IterAtOffset(2))
	})
	pasteIn(t, e, "<p>a</p>"+calcTable+"<p>c</p>")
	onMain(func() {
		if e.Undo(); e.HTML() != "<p>abc</p>" || e.CanUndo() {
			t.Errorf("taken back it is %s", e.HTML())
		}
	})
}

// After a table that was pasted, also a copied one, the cursor is below it.
func TestGTKTypingAfterAPastedTable(t *testing.T) {
	needGTK(t)
	e := shown(t, "")
	onMain(func() { offer(e, calcHTML, "x") })
	pasteIn(t, e, calcTable)
	below := func(e *Editor) {
		t.Helper()
		if it := e.buffer.IterAtMark(e.buffer.GetInsert()); !it.StartsLine() {
			t.Error("the cursor is beside the table")
		}
	}
	onMain(func() {
		below(e)
		typeText(e, "b")
		if got := e.HTML(); got != calcTable+"<p>b</p>" {
			t.Errorf("typed after the paste: %s", got)
		}
	})
	before := shown(t, "<p>a</p>"+fixedTable)
	onMain(func() {
		before.view.Emit("select-all", true)
		before.view.Emit("cut-clipboard")
	})
	pasteIn(t, before, "<p>a</p>"+fixedTable)
	onMain(func() {
		below(before)
		typeText(before, "b")
		if got := before.HTML(); got != "<p>a</p>"+fixedTable+"<p>b</p>" {
			t.Errorf("typed after pasting a copied one: %s", got)
		}
	})
}

// Into a cell, without formatting and with Paste Without Formatting a table
// is text; into a locked field nothing is pasted.
func TestGTKPasteTableAsText(t *testing.T) {
	needGTK(t)
	e := shown(t, "<table><tr><td>a</td><td>b</td></tr></table>")
	onMain(func() {
		offer(e, calcHTML, "x\ty")
		e.openCellAt(cellPlace{})
		inCell(t, e).view.Emit("paste-clipboard")
	})
	waitOnMain(t, "the text in the cell", func() bool {
		return e.HTML() == "<table><tr><td>ax\ty</td><td>b</td></tr></table>"
	})
	p := shown(t, "")
	onMain(func() { p.SetFormatting(false) })
	pasteIn(t, p, "<p>x\ty</p>")
	q := shown(t, "")
	onMain(func() { pressKey(t, q, gdk.KEY_V, gdk.ControlMask|gdk.ShiftMask) })
	waitOnMain(t, "the text without formatting", func() bool { return q.HTML() == "<p>x\ty</p>" })
	locked := shown(t, "<p>a</p>")
	onMain(func() {
		locked.SetEditable(false)
		locked.view.Emit("paste-clipboard")
		if locked.takesHTML() {
			t.Error("a locked field reads the clipboard")
		}
	})
}
