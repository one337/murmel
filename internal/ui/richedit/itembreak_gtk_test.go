package richedit

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
)

// Alt+Enter in a list item starts a new line of the same item: one
// bullet, one line of the text for the editor, <br/> in HTML; undo takes
// it back, and the text read again is the same.
func TestGTKAltEnterBreaksTheItem(t *testing.T) {
	needGTK(t)
	const want = "<ul><li>eins<br/>zwei</li><li>drei</li></ul>"
	for _, key := range []uint{gdk.KEY_Return, gdk.KEY_KP_Enter, gdk.KEY_ISO_Enter} {
		e := shown(t, "<ul><li>eins</li><li>drei</li></ul>")
		onMain(func() {
			it, _ := e.buffer.IterAtLine(0)
			it.ForwardToLineEnd()
			e.buffer.PlaceCursor(it)
			pressKey(t, e, key, gdk.AltMask)
			typeText(e, "zwei")
			if got := e.HTML(); got != want {
				t.Errorf("key %d: %s, want %s", key, got, want)
			}
			if n := e.buffer.LineCount(); n != 2 {
				t.Errorf("key %d: %d lines in the text, want the 2 items", key, n)
			}
			e.Undo()
			e.Undo()
			if got := e.HTML(); got != "<ul><li>eins</li><li>drei</li></ul>" {
				t.Errorf("key %d: undone %s", key, got)
			}
			e.Load(Parse(want))
			if got := e.HTML(); got != want || e.Changed() {
				t.Errorf("read again: %s, changed %v", got, e.Changed())
			}
		})
	}
}

// Alt+Enter replaces what is selected, does nothing in a locked field,
// and outside a list starts a new line as Enter does.
func TestGTKAltEnterElsewhere(t *testing.T) {
	needGTK(t)
	for _, c := range []struct{ name, in, want string }{
		{"paragraph", "<p>eins</p>", "<p>eins</p><p>zwei</p>"},
		{"heading", "<h3>eins</h3>", "<h3>eins</h3><p>zwei</p>"},
	} {
		e := shown(t, c.in)
		onMain(func() {
			cursorToEnd(e)
			pressKey(t, e, gdk.KEY_Return, gdk.AltMask)
			typeText(e, "zwei")
			if got := e.HTML(); got != c.want {
				t.Errorf("%s: %s, want %s", c.name, got, c.want)
			}
		})
	}
	e := shown(t, "<ul><li>eins zwei</li></ul>")
	onMain(func() {
		end := e.buffer.EndIter()
		start := end.Copy()
		start.BackwardChars(5) // " zwei"
		e.buffer.SelectRange(start, end)
		pressKey(t, e, gdk.KEY_Return, gdk.AltMask)
		typeText(e, "drei")
		if got, want := e.HTML(), "<ul><li>eins<br/>drei</li></ul>"; got != want {
			t.Errorf("over a selection: %s, want %s", got, want)
		}
		e.view.SetEditable(false)
		n := e.buffer.CharCount()
		pressKey(t, e, gdk.KEY_Return, gdk.AltMask)
		if got := e.buffer.CharCount(); got != n {
			t.Errorf("locked: %d characters, want %d as before", got, n)
		}
	})
}

// An item with line breaks that is an item no more becomes one line per
// line shown; Enter in it still makes a new item, with the rest of the
// text.
func TestGTKItemWithBreaksChanges(t *testing.T) {
	needGTK(t)
	const in = "<ul><li>eins<br/><b>zwei</b></li></ul>"
	e := shown(t, in)
	onMain(func() {
		e.ToggleList()
		if got, want := e.HTML(), "<p>eins</p><p><b>zwei</b></p>"; got != want {
			t.Errorf("no list any more: %s, want %s", got, want)
		}
		e.ToggleHeading()
		if got, want := e.HTML(), "<h2>eins</h2><h2><b>zwei</b></h2>"; got != want {
			t.Errorf("a heading: %s, want %s", got, want)
		}
		e.Load(Parse("<ul><li>eins<br/><br/>zwei</li></ul>"))
		e.ToggleHeading()
		if got, want := e.HTML(), "<h2>eins</h2><h2>zwei</h2>"; got != want {
			t.Errorf("a heading from an item with an empty line: %s, want %s", got, want)
		}
		e.Load(Parse(in))
		e.buffer.PlaceCursor(e.buffer.IterAtOffset(len([]rune("• ")) + 5 + 2)) // eins⏎zw|ei
		typeText(e, "\n")
		if got, want := e.HTML(), "<ul><li>eins<br/><b>zw</b></li><li><b>ei</b></li></ul>"; got != want {
			t.Errorf("Enter in the second line: %s, want %s", got, want)
		}
	})
}
