package richedit

import (
	"context"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
)

const brokenImage = `<img src="https://example.org/a.png" width="30"/>`

// pasteIn pastes the clipboard and waits for what comes of it.
func pasteIn(t *testing.T, e *Editor, want string) {
	t.Helper()
	onMain(func() { e.view.Emit("paste-clipboard") })
	got := ""
	defer func() {
		if got != want {
			t.Errorf("after the paste:\n%s\nwant\n%s", got, want)
		}
	}()
	waitOnMain(t, "the paste", func() bool { got = e.HTML(); return got == want })
	onMain(func() {
		for l := range e.buffer.LineCount() {
			if start, end := e.lineBounds(l); e.hasImage(start, end) && end.Offset()-start.Offset() != 1 {
				t.Errorf("line %d has a table and something else", l)
			}
		}
	})
}

// Tables, separator lines and images Murmel does not load stay when the
// text around them is cut and pasted, at another place too. The paste is
// one step of the history.
func TestGTKCutAndPasteKeepsTables(t *testing.T) {
	needGTK(t)
	const first, last = `<p>a <u>b</u></p>`, `<p>z</p>`
	const middle = fixedTable + `<p align="center">c</p>` + brokenImage + `<hr/><p>d</p>`
	for _, tt := range []struct {
		name     string
		from, to int // lines
		pasteAt  int // line, once cut
		want     string
	}{
		{"all", 0, -1, 0, first + middle + last},
		{"from the middle to the start", 1, 6, 0, middle + first + last},
		{"back to its place", 1, 6, 1, first + middle + last},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := shown(t, first+middle+last)
			var before string
			onMain(func() {
				before = e.HTML()
				start, end := e.buffer.StartIter(), e.buffer.EndIter()
				if tt.to > 0 {
					start, _ = e.buffer.IterAtLine(tt.from)
					end, _ = e.buffer.IterAtLine(tt.to)
				}
				e.buffer.SelectRange(start, end)
				e.view.Emit("cut-clipboard")
				if strings.Contains(e.HTML(), "table") {
					t.Error("the table was not cut")
				}
				it, _ := e.buffer.IterAtLine(tt.pasteAt)
				e.buffer.PlaceCursor(it)
			})
			pasteIn(t, e, tt.want)
			onMain(func() {
				after := e.HTML()
				e.Undo()
				if strings.Contains(e.HTML(), "table") {
					t.Error("undo does not take the paste back")
				}
				e.Undo()
				if got := e.HTML(); got != before {
					t.Errorf("undone: %s", got)
				}
				e.Redo()
				e.Redo()
				if got := e.HTML(); got != after {
					t.Errorf("made again: %s", got)
				}
			})
		})
	}
}

// A table copied on its own is pasted, again and again, and inside text it
// gets a line of its own.
func TestGTKPasteOnlyATable(t *testing.T) {
	needGTK(t)
	e := shown(t, fixedTable+"<p>ab</p>")
	onMain(func() {
		start, _ := e.buffer.IterAtLine(0)
		end := start.Copy()
		end.ForwardChar()
		e.buffer.SelectRange(start, end)
		e.view.Emit("copy-clipboard")
		it, _ := e.buffer.IterAtLineOffset(1, 1)
		e.buffer.PlaceCursor(it)
	})
	pasteIn(t, e, fixedTable+"<p>a</p>"+fixedTable+"<p>b</p>")
	onMain(func() { e.buffer.PlaceCursor(e.buffer.EndIter()) })
	pasteIn(t, e, fixedTable+"<p>a</p>"+fixedTable+"<p>b</p>"+fixedTable)
	onMain(func() {
		e.Undo()
		if got, want := e.HTML(), fixedTable+"<p>a</p>"+fixedTable+"<p>b</p>"; got != want {
			t.Errorf("undone: %s, want %s", got, want)
		}
		e.Redo()
		start, _ := e.buffer.IterAtLine(3)
		e.buffer.PlaceCursor(start)
	})
	// Right before text.
	pasteIn(t, e, fixedTable+"<p>a</p>"+fixedTable+fixedTable+"<p>b</p>"+fixedTable)
	onMain(func() { e.Undo() })
	// Over a selection.
	onMain(func() {
		it, _ := e.buffer.IterAtLine(1)
		end := it.Copy()
		end.ForwardToLineEnd()
		e.buffer.SelectRange(it, end)
	})
	pasteIn(t, e, strings.Repeat(fixedTable, 3)+"<p>b</p>"+fixedTable)
	onMain(func() {
		e.Undo()
		if got := strings.Count(e.HTML(), "<table"); got != 3 {
			t.Errorf("%d tables after undo, want 3", got)
		}
	})
}

// The text goes into a list, with bullets for its lines; copying with nothing selected changes nothing.
func TestGTKPasteTablesIntoAList(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct{ name, copied, want string }{
		{"text", "<p>x</p>" + fixedTable + "<p>y</p>", "<ul><li>ax</li></ul>" + fixedTable + "<ul><li>ybc</li></ul>"},
		{"list", "<ul><li>x</li></ul>" + fixedTable + "<ul><li>y</li></ul>", "<ul><li>ax</li></ul>" + fixedTable + "<ul><li>ybc</li></ul>"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := shown(t, tt.copied+"<ul><li>abc</li></ul>")
			onMain(func() {
				end, _ := e.buffer.IterAtLine(2)
				end.ForwardToLineEnd()
				e.buffer.SelectRange(e.buffer.StartIter(), end)
				e.view.Emit("copy-clipboard")
				at, _ := e.buffer.IterAtLineOffset(3, len([]rune("• "))+1)
				e.buffer.PlaceCursor(at)
				e.view.Emit("copy-clipboard") // nothing selected
			})
			pasteIn(t, e, tt.copied+tt.want)
			onMain(func() {
				for l := range e.buffer.LineCount() {
					if e.hasBullet(l) && e.lineText(l) == "" {
						t.Errorf("an empty item in line %d", l)
					}
				}
			})
		})
	}
}

// Others get a copied table as text, and a later copy without one forgets
// it.
func TestGTKCopiedTableAsText(t *testing.T) {
	needGTK(t)
	e := shown(t, "<p>a</p>"+fixedTable+"<hr/><p>b</p>")
	read := func() string {
		got, done := "", false
		onMain(func() {
			clip := e.view.Clipboard()
			clip.ReadTextAsync(context.Background(), func(res gio.AsyncResulter) {
				got, _ = clip.ReadTextFinish(res)
				done = true
			})
		})
		waitOnMain(t, "the text", func() bool { return done })
		return got
	}
	onMain(func() {
		e.buffer.SelectRange(e.buffer.StartIter(), e.buffer.EndIter())
		e.view.Emit("copy-clipboard")
	})
	if got, want := read(), "a\nDay\tTime\nThursday\teight\n\nb"; got != want {
		t.Errorf("text %q, want %q", got, want)
	}
	onMain(func() {
		it, _ := e.buffer.IterAtLine(3)
		e.buffer.SelectRange(it, e.buffer.EndIter())
		e.view.Emit("copy-clipboard")
		e.buffer.PlaceCursor(e.buffer.EndIter())
	})
	if got := read(); got != "b" {
		t.Errorf("text %q, want b", got)
	}
	pasteIn(t, e, "<p>a</p>"+fixedTable+"<hr/><p>bb</p>")
}

// What others put on the clipboard is pasted as it is.
func TestGTKPasteAfterAnotherCopy(t *testing.T) {
	needGTK(t)
	e := shown(t, fixedTable+"<p>b</p>")
	onMain(func() {
		e.buffer.SelectRange(e.buffer.StartIter(), e.buffer.EndIter())
		e.view.Emit("copy-clipboard")
		e.view.Clipboard().SetText("\nb")
		e.buffer.PlaceCursor(e.buffer.EndIter())
	})
	pasteIn(t, e, fixedTable+"<p>b</p><p>b</p>")
}

// Text that comes in between the keystroke and the paste is not taken for
// the pasted text.
func TestGTKTypingWhilePastingATable(t *testing.T) {
	needGTK(t)
	e := shown(t, fixedTable+"<p>b</p>")
	onMain(func() {
		e.buffer.SelectRange(e.buffer.StartIter(), e.buffer.EndIter())
		e.view.Emit("copy-clipboard")
		e.buffer.PlaceCursor(e.buffer.EndIter())
		e.view.Emit("paste-clipboard")
		e.view.Emit("insert-at-cursor", "xyz")
	})
	const want = fixedTable + "<p>bxyz</p>" + fixedTable + "<p>b</p>"
	got := ""
	defer func() {
		if got != want {
			t.Errorf("text %s, want %s", got, want)
		}
	}()
	waitOnMain(t, "the paste", func() bool { got = e.HTML(); return got == want })
}

// Where nothing may be changed, nothing is pasted.
func TestGTKPasteTableReadOnly(t *testing.T) {
	needGTK(t)
	e := shown(t, fixedTable+"<p>b</p>")
	onMain(func() {
		start := e.buffer.StartIter()
		end := start.Copy()
		end.ForwardChar()
		e.buffer.SelectRange(start, end)
		e.view.Emit("copy-clipboard")
		e.view.SetEditable(false)
		e.buffer.PlaceCursor(e.buffer.EndIter())
		e.view.Emit("paste-clipboard")
		if e.Changed() || e.CanUndo() {
			t.Error("pasted into a text that cannot be changed")
		}
	})
}
