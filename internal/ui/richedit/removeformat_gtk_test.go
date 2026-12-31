package richedit

import (
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
)

// Removing the formatting takes the look off the selected text, or off the
// paragraph at the cursor, and makes headings paragraphs. Lists, links,
// tables and images stay. It is one step to undo, which gives back the text
// as it was loaded.
func TestGTKRemoveFormat(t *testing.T) {
	needGTK(t)
	const (
		all   = `<b>a</b> <i>b</i> <u>c</u> <s>d</s> <tt>e</tt> <sub>f</sub> <sup>g</sup> <span style="color:#ff0000">h</span> <span style="font-size:20pt">i</span>`
		table = `<table border="1"><tr><td><b>x</b></td><td>y</td></tr></table>`
	)
	everything := func(e *Editor) { e.Buffer().SelectRange(e.Buffer().StartIter(), e.Buffer().EndIter()) }
	at := func(off int) func(e *Editor) {
		return func(e *Editor) { e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(off)) }
	}
	sel := func(from, to int) func(e *Editor) { return func(e *Editor) { selectRange(e, from, to) } }
	for _, c := range []struct {
		name, in string
		where    func(e *Editor)
		want     string // "" for nothing to remove
	}{
		{"every look", "<p>" + all + "</p>", everything, "<p>a b c d e f g h i</p>"},
		{"part of a line", "<p><b>one two three</b></p>", sel(4, 7), "<p><b>one </b>two<b> three</b></p>"},
		{"the paragraph at the cursor", "<p><b>one</b></p><p><b>two</b> <i>x</i></p><p><b>three</b></p>", at(5), "<p><b>one</b></p><p>two x</p><p><b>three</b></p>"},
		{"headings", "<h1>one</h1><h2>two <i>x</i></h2><p>three</p>", everything, "<p>one</p><p>two x</p><p>three</p>"},
		{"a heading after the selection", "<p><b>one</b></p><h2>two</h2>", sel(0, 4), "<p>one</p><h2>two</h2>"},
		{"a list", `<ol start="3"><li><b>one</b><ul><li><i>two</i></li></ul></li><li>three</li></ol>`, everything,
			`<ol start="3"><li>one<ul><li>two</li></ul></li><li>three</li></ol>`},
		{"a link", `<p><b>see <a href="https://example.org/">here</a></b></p>`, everything, `<p>see <a href="https://example.org/">here</a></p>`},
		{"a table and an image", `<p><b>one</b></p>` + table + `<img src="https://example.org/x.png"/><p><b>two</b></p>`, everything,
			`<p>one</p>` + table + `<img src="https://example.org/x.png"/><p>two</p>`},
		{"a background", `<p><span style="background-color:#ffff00">one</span></p><p style="font-family:'Serif'">two</p>`, at(1),
			`<p>one</p><p style="font-family:'Serif'">two</p>`},
		{"a font", `<p><span style="background-color:#ffff00">one</span></p><p><span style="font-family:'Serif'">two</span></p>`, at(5),
			`<p><span style="background-color:#ffff00">one</span></p><p>two</p>`},
		{"plain text", `<p style="margin-top:12px">one <a href="https://example.org/">two</a></p>`, everything, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := shown(t, "")
			onMain(func() {
				e.LoadHTML(c.in)
				before := e.HTML()
				c.where(e)
				from := e.state()
				pressKey(t, e, gdk.KEY_m, gdk.ControlMask)
				if c.want == "" {
					if e.HTML() != before || e.CanUndo() {
						t.Errorf("text without formatting changed: %s, a step to undo: %v", e.HTML(), e.CanUndo())
					}
					return
				}
				if got, want := HTML(Parse(e.HTML())), HTML(Parse(c.want)); got != want {
					t.Errorf("got  %s\nwant %s", got, want)
				}
				for _, gone := range []string{"background", "Serif"} {
					if strings.Contains(e.HTML(), gone) != strings.Contains(c.want, gone) {
						t.Errorf("%s: %s", gone, e.HTML())
					}
				}
				for l := range e.Buffer().LineCount() {
					if n := e.headingLevel(l); n != 0 {
						t.Errorf("line %d is still marked as heading %d", l, n)
					}
				}
				if to := e.state(); to.insert != from.insert || to.bound != from.bound {
					t.Errorf("the selection is %d-%d, want %d-%d as before", to.insert, to.bound, from.insert, from.bound)
				}
				pressKey(t, e, gdk.KEY_z, gdk.ControlMask)
				if e.HTML() != before || e.CanUndo() {
					t.Errorf("after one Ctrl+Z:\n%s\nwant\n%s", e.HTML(), before)
				}
			})
		})
	}
}

// What is typed next is plain too, and the buttons show it.
func TestGTKRemoveFormatForTyping(t *testing.T) {
	needGTK(t)
	e := shown(t, "")
	onMain(func() {
		e.BoldButton().Emit("clicked")
		pressKey(t, e, gdk.KEY_m, gdk.ControlMask)
		if e.BoldButton().Active() {
			t.Error("Bold is still pressed")
		}
		typeKeys(e, "x")
		if got := e.HTML(); strings.Contains(got, "<b>") {
			t.Errorf("typed %s", got)
		}
	})
}

// From the context menu, which offers it only where there is formatting.
func TestGTKRemoveFormatFromTheMenu(t *testing.T) {
	needGTK(t)
	e := shown(t, "")
	enabled := func() bool {
		pressMenuKey(e, gdk.KEY_Menu, 0)
		defer closeMenus(e)
		return e.menuActions["remove-format"].Enabled()
	}
	onMain(func() {
		e.LoadHTML("<p>one</p><p><b>two</b></p>")
		e.Buffer().PlaceCursor(e.Buffer().StartIter())
		if enabled() {
			t.Error("offered for plain text")
		}
		e.Buffer().PlaceCursor(e.Buffer().EndIter())
		if !enabled() {
			t.Error("not offered for bold text")
		}
		e.View().ActivateAction(menuGroup+".remove-format", nil)
		if got := HTML(Parse(e.HTML())); strings.Contains(got, "<b>") {
			t.Errorf("after the menu's entry: %s", got)
		}
		e.View().SetEditable(false)
		e.LoadHTML("<p><b>two</b></p>")
		if enabled() {
			t.Error("offered in a text that cannot be edited")
		}
	})
}

// In a table cell it is for the text of the cell alone, by the key and from
// the menu.
func TestGTKRemoveFormatInACell(t *testing.T) {
	needGTK(t)
	in := func(a string) string {
		return "<p><b>one</b></p>" + tableStart + "<tr><td>" + a + "</td><td><b>y</b></td></tr></table>"
	}
	for name, do := range map[string]func(e *Editor){
		"key":  func(e *Editor) { cellKey(t, e, gdk.KEY_m, gdk.ControlMask) },
		"menu": func(e *Editor) { e.View().ActivateAction(menuGroup+".remove-format", nil) },
	} {
		e := shown(t, "")
		onMain(func() {
			e.LoadHTML(in("<b>x</b>"))
			before := e.HTML()
			e.openCellAt(cellPlace{line: 1})
			e.syncMenu()
			do(e)
			if got, want := HTML(Parse(e.HTML())), HTML(Parse(in("x"))); got != want {
				t.Errorf("%s: got  %s\nwant %s", name, got, want)
			}
			e.Undo()
			if e.HTML() != before || e.cell.ed.CanUndo() {
				t.Errorf("%s: after one step back: %s, more steps: %v", name, e.HTML(), e.cell.ed.CanUndo())
			}
		})
	}
}
