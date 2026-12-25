package richedit

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/atspitest"
)

func keyTab(t *testing.T) func(*Editor) {
	return func(e *Editor) { pressKey(t, e, gdk.KEY_Tab, 0) }
}

func keyShiftTab(t *testing.T) func(*Editor) {
	return func(e *Editor) { pressKey(t, e, gdk.KEY_ISO_Left_Tab, gdk.ShiftMask) }
}

func do(steps ...func(*Editor)) func(*Editor) {
	return func(e *Editor) {
		for _, s := range steps {
			s(e)
		}
	}
}

// Numbers and levels follow every change, and one step to undo takes it
// back.
func TestGTKListEditing(t *testing.T) {
	needGTK(t)
	const (
		numbers = "<ol><li>eins</li><li>zwei</li><li>drei</li></ol>"
		nested  = `<ol><li>eins<ol type="a"><li>u</li><li>v</li></ol></li><li>zwei</li></ol>`
	)
	tab, back := keyTab(t), keyShiftTab(t)
	ctrlShift := func(key uint) func(*Editor) {
		return func(e *Editor) { pressKey(t, e, key, gdk.ControlMask|gdk.ShiftMask) }
	}
	for _, c := range []struct {
		name, doc, at string
		do            func(*Editor)
		text, html    string
	}{
		{"Enter", numbers, "1. eins|\n2. zwei\n3. drei", typed("\n"), "1. eins\n2. |\n3. zwei\n4. drei", numbers},
		{"text on the new item", numbers, "1. eins|\n2. zwei\n3. drei", do(typed("\n"), typed("x")), "1. eins\n2. x|\n3. zwei\n4. drei", "<ol><li>eins</li><li>x</li><li>zwei</li><li>drei</li></ol>"},
		{"Enter in an item with a start", `<ol start="9"><li>ab</li><li>c</li></ol>`, "9. a|b\n10. c", typed("\n"), "9. a\n10. |b\n11. c", `<ol start="9"><li>a</li><li>b</li><li>c</li></ol>`},
		{"an item deleted", numbers, "1. eins\n2. |zwei\n3. |drei", keyBackspace, "1. eins\n2. |drei", "<ol><li>eins</li><li>drei</li></ol>"},
		{"Backspace at the start", numbers, "1. eins\n2. |zwei\n3. drei", keyBackspace, "1. eins\n|zwei\n1. drei", "<ol><li>eins</li></ol><p>zwei</p><ol><li>drei</li></ol>"},
		{"Ctrl+Backspace at the start", numbers, "1. eins\n2. |zwei\n3. drei", func(e *Editor) { pressKey(t, e, gdk.KEY_BackSpace, gdk.ControlMask) }, "1. eins\n|zwei\n1. drei", "<ol><li>eins</li></ol><p>zwei</p><ol><li>drei</li></ol>"},
		{"Enter on an empty item in a list in another", nested, "1. eins\na. u\nb. v|\n2. zwei", do(typed("\n"), typed("\n"), typed("x")), "1. eins\na. u\nb. v\n2. x|\n3. zwei",
			`<ol><li>eins<ol type="a"><li>u</li><li>v</li></ol></li><li>x</li><li>zwei</li></ol>`},
		{"Enter on an empty item", numbers, "1. eins\n2. zwei\n3. drei|", do(typed("\n"), typed("\n"), typed("x")), "1. eins\n2. zwei\n3. drei\nx|", numbers + "<p>x</p>"},

		{"Tab", numbers, "1. eins\n2. zw|ei\n3. drei", tab, "1. eins\na. zw|ei\n2. drei", `<ol><li>eins<ol type="a"><li>zwei</li></ol></li><li>drei</li></ol>`},
		{"Tab joins the list there", nested, "1. eins\na. u\nb. v\n2. |zwei", tab, "1. eins\na. u\nb. v\nc. |zwei", `<ol><li>eins<ol type="a"><li>u</li><li>v</li><li>zwei</li></ol></li></ol>`},
		{"Tab takes the inner list along", "<ul><li>a</li><li>b<ul><li>c</li></ul></li><li>d</li></ul>", "• a\n• b|\n◦ c\n• d", tab, "• a\n◦ b|\n▪ c\n• d", "<ul><li>a<ul><li>b<ul><li>c</li></ul></li></ul></li><li>d</li></ul>"},
		{"Tab on several items", numbers, "1. eins\n2. z|wei\n3. dr|ei", tab, "1. eins\na. zwei\nb. dr|ei", `<ol><li>eins<ol type="a"><li>zwei</li><li>drei</li></ol></li></ol>`},
		{"Shift+Tab", nested, "1. eins\na. u|\nb. v\n2. zwei", back, "1. eins\n2. u|\na. v\n3. zwei", `<ol><li>eins</li><li>u<ol type="a"><li>v</li></ol></li><li>zwei</li></ol>`},
		{"Shift+Tab into bullets", "<ul><li>a<ol><li>b</li></ol></li></ul>", "• a\n1. b|", back, "• a\n• b|", "<ul><li>a</li><li>b</li></ul>"},

		{"numbers", "<p>a</p><p>b</p>", "|a\nb|", ctrlShift(gdk.KEY_N), "1. a\n2. b|", "<ol><li>a</li><li>b</li></ol>"},
		{"numbers off", numbers, "1. eins\n2. zw|ei\n3. drei", ctrlShift(gdk.KEY_N), "1. eins\nzw|ei\n1. drei", "<ol><li>eins</li></ol><p>zwei</p><ol><li>drei</li></ol>"},
		{"bullets to numbers", "<ul><li>a<ul><li>b</li></ul></li></ul>", "• |a\n◦ b|", ctrlShift(gdk.KEY_N), "1. a\na. b|", `<ol><li>a<ol type="a"><li>b</li></ol></li></ol>`},
		{"numbers to bullets", numbers, "1. ei|ns\n2. zw|ei\n3. drei", ctrlShift(gdk.KEY_L), "• eins\n• zw|ei\n1. drei", "<ul><li>eins</li><li>zwei</li></ul><ol><li>drei</li></ol>"},
		{"numbers join the list before", `<ol type="I"><li>a</li></ol><p>b</p>`, "I. a\nb|", ctrlShift(gdk.KEY_N), "I. a\nII. b|", `<ol type="I"><li>a</li><li>b</li></ol>`},
		{"an item and a paragraph", "<ol><li>a</li></ol><p>b</p>", "1. |a\nb|", ctrlShift(gdk.KEY_N), "1. a\n2. b|", "<ol><li>a</li><li>b</li></ol>"},
		{"several join the list before", `<ol type="I"><li>a</li></ol><p>b</p><p>c</p>`, "I. a\n|b\nc|", ctrlShift(gdk.KEY_N), "I. a\nII. b\nIII. c|", `<ol type="I"><li>a</li><li>b</li><li>c</li></ol>`},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := shown(t, c.doc)
			warnings := catchWarnings(t)
			onMain(func() {
				place(t, e, c.at)
				before := bufferText(e)
				c.do(e)
				if got := marked(e); got != c.text {
					t.Errorf("text %q, want %q", got, c.text)
				}
				if got := e.HTML(); got != c.html {
					t.Errorf("HTML %s, want %s", got, c.html)
				}
				after := bufferText(e)
				for e.CanUndo() {
					e.Undo()
				}
				if got := bufferText(e); got != before || e.Changed() {
					t.Errorf("after undo %q, want %q, changed %v", got, before, e.Changed())
				}
				for e.CanRedo() {
					e.Redo()
				}
				if got := bufferText(e); got != after {
					t.Errorf("after redo %q, want %q", got, after)
				}
			})
			if w := warnings(); len(w) > 0 {
				t.Errorf("GTK warned: %q", w)
			}
		})
	}
}

// Where Tab cannot move an item, and outside of lists, it is left to GTK,
// which moves the focus on: nobody is caught in a list.
func TestGTKTabLeavesAList(t *testing.T) {
	needGTK(t)
	for _, c := range []struct {
		doc, at   string
		tab, back bool // whether the editor takes the key
	}{
		{"<p>a</p>", "a|", false, false},
		{"<ul><li>a</li><li>b</li></ul>", "• a|\n• b", false, false},
		{"<ul><li>a</li><li>b</li></ul>", "• a\n• b|", true, false},
		{"<ul><li>a<ul><li>b</li></ul></li></ul>", "• a\n◦ b|", false, true},
		{"<ul><li>a</li></ul><p>b</p><ul><li>c</li></ul>", "• a\nb\n• c|", false, false},
		{"<ul><li>a</li><li>b</li></ul><p>c</p>", "• a\n• |b\nc|", false, false},
	} {
		for _, back := range []bool{false, true} {
			e := shown(t, c.doc)
			onMain(func() {
				if e.view.AcceptsTab() {
					t.Error("Tab writes a tab")
				}
				place(t, e, c.at)
				before := e.HTML()
				key, mods, want := uint(gdk.KEY_Tab), gdk.ModifierType(0), c.tab
				if back {
					key, mods, want = gdk.KEY_ISO_Left_Tab, gdk.ShiftMask, c.back
				}
				if got := e.onKey(key, mods); got != want || got != (e.HTML() != before) {
					t.Errorf("%q: shift %v: taken %v, want %v, text %s", c.at, back, got, want, e.HTML())
				}
			})
		}
	}
	// In a table it goes to the next cell, also from a list there.
	e := shown(t, "<table><tr><td><ul><li>a</li><li>b</li></ul></td><td>x</td></tr></table>")
	onMain(func() {
		e.openCellAt(cellPlace{})
		cursorToEnd(inCell(t, e))
		cellKey(t, e, gdk.KEY_Tab, 0)
		if got := bufferText(inCell(t, e)); got != "x" {
			t.Errorf("Tab in a list in a table goes to %q", got)
		}
	})
	e = shown(t, "<ul><li>a</li><li>b</li></ul>")
	onMain(func() {
		cursorToEnd(e)
		if e.onKey(gdk.KEY_Tab, gdk.ControlMask) {
			t.Error("Ctrl+Tab indents")
		}
		e.SetFormatting(false)
		if e.onKey(gdk.KEY_Tab, 0) {
			t.Error("Tab indents where no formatting is allowed")
		}
		e.SetFormatting(true)
		for range 20 {
			e.onKey(gdk.KEY_Tab, 0)
		}
		if got := e.Lines()[1].Depth; got != 1 {
			t.Errorf("an item is %d levels below the one before", got)
		}
	})
}

// The text of all items of a list starts at the same place, whatever their
// numbers; that of a list inside another further in; wrapped lines too.
func TestGTKItemsLineUp(t *testing.T) {
	needGTK(t)
	e := shown(t, `<ol start="9"><li>a</li><li>b<ol type="i"><li>c</li><li>d</li><li>`+strings.Repeat("e ", 400)+`</li></ol></li></ol>`)
	numbers := shown(t, `<ol><li>a</li></ol><p>b</p><ol start="9999"><li>c</li><li>d</li></ol>`)
	waitOnMain(t, "a layout", func() bool { return e.view.Width() > 0 && e.view.VisibleRect().Width() > 0 })
	onMain(func() {
		x := func(line, offset int) int {
			it, _ := e.buffer.IterAtLineOffset(line, e.markerLen(line)+offset)
			return e.view.IterLocation(it).X()
		}
		near := func(a, b int) bool { return a-b <= 1 && b-a <= 1 }
		if !near(x(0, 0), x(1, 0)) || !near(x(2, 0), x(3, 0)) || !near(x(2, 0), x(4, 0)) || !near(x(2, 0)-x(0, 0), 20) {
			t.Errorf("the items start at %d %d, %d %d %d", x(0, 0), x(1, 0), x(2, 0), x(3, 0), x(4, 0))
		}
		for _, l := range []int{0, 2} { // no number stands outside
			it, _ := numbers.buffer.IterAtLine(l)
			if got := numbers.view.IterLocation(it).X(); got < numbers.view.LeftMargin() {
				t.Errorf("the number in line %d starts at %d", l, got)
			}
		}
		first, _ := numbers.buffer.IterAtLineOffset(2, numbers.markerLen(2))
		second, _ := numbers.buffer.IterAtLineOffset(3, numbers.markerLen(3))
		if a, b := numbers.view.IterLocation(first).X(), numbers.view.IterLocation(second).X(); !near(a, b) {
			t.Errorf("items with wide numbers start at %d and %d", a, b)
		}
		it, _ := e.buffer.IterAtLineOffset(4, e.markerLen(4))
		if !e.view.ForwardDisplayLine(it) || !near(e.view.IterLocation(it).X(), x(2, 0)) {
			t.Errorf("the wrapped line starts at %d", e.view.IterLocation(it).X())
		}
	})
}

// The list button's menu does what the shortcuts do, says what the lines
// are, and gives the focus back to the text, also in a table cell.
func TestGTKListButton(t *testing.T) {
	needGTK(t)
	for _, inCell := range []bool{false, true} {
		doc := "<p>a</p><p>b</p>"
		if inCell {
			doc = "<table><tr><td>a<br/>b</td><td>x</td></tr></table>"
		}
		e := shown(t, doc)
		var rows []*gtk.Button
		onMain(func() {
			e.view.GrabFocus()
			if inCell {
				e.openCellAt(cellPlace{})
			}
			in := e.active()
			in.buffer.SelectRange(in.buffer.StartIter(), in.buffer.EndIter())
			rows = buttonsIn(e.listBtn.Popover())
			if len(rows) != 4 {
				t.Errorf("%d entries", len(rows))
			}
			e.listBtn.Popup()
		})
		if len(rows) != 4 {
			return
		}
		choose := func(n int, on [4]bool, want string) {
			t.Helper()
			waitOnMain(t, "the menu", func() bool { return e.listBtn.Popover().Mapped() })
			onMain(func() {
				for i, r := range rows {
					if r.Sensitive() != on[i] {
						t.Errorf("in a cell %v, before %s: entry %d can be used: %v", inCell, want, i, r.Sensitive())
					}
				}
				rows[n].Emit("clicked")
				if got := HTML(e.active().Lines()); got != want {
					t.Errorf("in a cell %v: %s, want %s", inCell, got, want)
				}
			})
			waitOnMain(t, "the focus in the text", func() bool { return !e.listBtn.Popover().Mapped() && e.active().view.IsFocus() })
		}
		choose(1, [4]bool{true, true, false, false}, "<ol><li>a</li><li>b</li></ol>")
		onMain(func() { cursorToEnd(e.active()); e.listBtn.Popup() })
		choose(2, [4]bool{true, true, true, false}, `<ol><li>a<ol type="a"><li>b</li></ol></li></ol>`)
		onMain(func() { e.listBtn.Popup() })
		choose(3, [4]bool{true, true, false, true}, "<ol><li>a</li><li>b</li></ol>")
		onMain(func() { e.listBtn.Popup() })
		choose(0, [4]bool{true, true, true, false}, "<ol><li>a</li></ol><ul><li>b</li></ul>")
		onMain(func() {
			e.SetEditable(false)
			if e.listBtn.Sensitive() {
				t.Error("the button can be used in a locked text")
			}
		})
	}
}

// buttonsIn are the buttons in w.
func buttonsIn(w gtk.Widgetter) (all []*gtk.Button) {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if b, ok := c.(*gtk.Button); ok {
			all = append(all, b)
			continue
		}
		all = append(all, buttonsIn(c)...)
	}
	return all
}

// Items that are copied keep their level and kind; their numbers are those
// of the place they come to. Without its marker the text of an item is a
// paragraph, and what stood behind the cursor goes on the list.
func TestGTKPasteItems(t *testing.T) {
	needGTK(t)
	e := shown(t, `<ol><li>a<ol type="a"><li>u</li><li>v</li></ol></li><li>b</li></ol><p>c</p>`)
	onMain(func() {
		place(t, e, "1. a\na. |u\nb. v\n2. |b\nc")
		e.view.Emit("copy-clipboard")
	})
	waitClipboard(t, e, "u\nb. v\n2. ")
	onMain(func() {
		place(t, e, "1. a\na. u\nb. v\n2. b\n|c")
		e.view.Emit("paste-clipboard")
	})
	waitText(t, e, "1. a\na. u\nb. v\n2. b\nu\na. v\nb. c")
	onMain(func() {
		e.Undo()
		if got := bufferText(e); got != "1. a\na. u\nb. v\n2. b\nc" {
			t.Errorf("after one undo: %q", got)
		}
	})
}

// Screen readers hear what the entries of the list button's menu are and
// whether the item has them, and where an item is that was indented.
func TestGTKListsOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKListsOverATSPI") {
		return
	}
	e := shown(t, "<ol><li>a</li><li>b</li></ol>")
	root := atspitest.Root(t)
	said := root.Announcements(t)
	find := func(role, name string) atspitest.Node {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if all := root.Find(role, name); len(all) == 1 {
				return all[0]
			}
		}
		t.Fatalf("not one %s %q but %d", role, name, len(root.Find(role, name)))
		return atspitest.Node{}
	}
	find("text box", "")
	onMain(func() {
		e.view.GrabFocus()
		cursorToEnd(e)
		pressKey(t, e, gdk.KEY_Tab, 0)
		pressKey(t, e, gdk.KEY_ISO_Left_Tab, gdk.ShiftMask)
	})
	want := []string{"Level 2, a.", "Level 1, 2."}
	var got []string
	for deadline := time.Now().Add(5 * time.Second); len(got) < len(want) && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		got = said()
	}
	if !slices.Equal(got, want) {
		t.Errorf("said %q, want %q", got, want)
	}
	onMain(func() { e.listBtn.Popup() })
	for name, checked := range map[string]bool{"Bullet List": false, "Numbered List": true} {
		if n := find("menu item checkbox", name); n.Checked() != checked {
			t.Errorf("%s: checked %v", name, !checked)
		}
	}
	find("menu item", "Indent")
	find("menu item", "Outdent")
}
