package richedit

import (
	"slices"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// place puts the cursor where "|" is in marked, the text; two of them mark
// what is selected.
func place(t *testing.T, e *Editor, marked string) {
	t.Helper()
	plain := strings.ReplaceAll(marked, "|", "")
	if got := bufferText(e); got != plain {
		t.Errorf("text is %q, want %q", got, plain)
		return
	}
	first := len([]rune(marked[:strings.Index(marked, "|")]))
	last := len([]rune(marked[:strings.LastIndex(marked, "|")]))
	if first == last {
		e.buffer.PlaceCursor(e.buffer.IterAtOffset(first))
	} else {
		e.buffer.SelectRange(e.buffer.IterAtOffset(last-1), e.buffer.IterAtOffset(first))
	}
}

// marked is the text with a "|" at the cursor.
func marked(e *Editor) string {
	r := []rune(bufferText(e))
	at := e.buffer.IterAtMark(e.buffer.GetInsert()).Offset()
	return string(r[:at]) + "|" + string(r[at:])
}

func keyBackspace(e *Editor) { e.view.Emit("backspace") }
func keyDelete(e *Editor)    { e.view.Emit("delete-from-cursor", gtk.DeleteChars, 1) }
func keyCut(e *Editor)       { e.view.Emit("cut-clipboard") }
func selectAll(e *Editor)    { e.view.Emit("select-all", true) }
func move(step gtk.MovementStep, count int, extend bool) func(*Editor) {
	return func(e *Editor) { e.view.Emit("move-cursor", step, count, extend) }
}

var (
	keyHome      = move(gtk.MovementDisplayLineEnds, -1, false)
	keyLeft      = move(gtk.MovementVisualPositions, -1, false)
	keyRight     = move(gtk.MovementVisualPositions, 1, false)
	keyShiftHome = move(gtk.MovementDisplayLineEnds, -1, true)
	keyShiftLeft = move(gtk.MovementVisualPositions, -1, true)
)

func typed(s string) func(*Editor) { return func(e *Editor) { typeText(e, s) } }

const (
	listDoc  = "<p>vor</p><ul><li>eins</li><li>zwei</li></ul><p>nach</p>"
	listText = "vor\n• eins\n• zwei\nnach"
)

// Every way to delete takes whole bullets only, leaves none behind, and
// the line keeps its kind; one step to undo gives everything back.
func TestGTKDeletingInLists(t *testing.T) {
	needGTK(t)
	for _, c := range []struct {
		name, doc, at string
		key           func(*Editor)
		text, html    string
	}{
		{"Backspace at the start of an item", listDoc, "vor\n• eins\n• |zwei\nnach", keyBackspace,
			"vor\n• eins\n|zwei\nnach", "<p>vor</p><ul><li>eins</li></ul><p>zwei</p><p>nach</p>"},
		{"Backspace on the only item", "<ul><li>eins</li></ul>", "• |eins", keyBackspace, "|eins", "<p>eins</p>"},
		{"Backspace in an item's text", listDoc, "vor\n• e|ins\n• zwei\nnach", keyBackspace,
			"vor\n• |ins\n• zwei\nnach", "<p>vor</p><ul><li>ins</li><li>zwei</li></ul><p>nach</p>"},
		{"Backspace after the list", listDoc, "vor\n• eins\n• zwei\n|nach", keyBackspace,
			"vor\n• eins\n• zwei|nach", "<p>vor</p><ul><li>eins</li><li>zweinach</li></ul>"},
		{"Delete at the end of an item", listDoc, "vor\n• eins|\n• zwei\nnach", keyDelete,
			"vor\n• eins|zwei\nnach", "<p>vor</p><ul><li>einszwei</li></ul><p>nach</p>"},
		{"Delete before the list", listDoc, "vor|\n• eins\n• zwei\nnach", keyDelete,
			"vor|eins\n• zwei\nnach", "<p>voreins</p><ul><li>zwei</li></ul><p>nach</p>"},
		{"Delete at the end of the list", listDoc, "vor\n• eins\n• zwei|\nnach", keyDelete,
			"vor\n• eins\n• zwei|nach", "<p>vor</p><ul><li>eins</li><li>zweinach</li></ul>"},
		{"Delete on an empty line before an item", "<p>a</p><p><br/></p><ul><li>eins</li></ul>", "a\n|\n• eins", keyDelete,
			"a\n• |eins", "<p>a</p><ul><li>eins</li></ul>"},
		{"Delete before a heading", "<p>x</p><h3>K</h3>", "x|\nK", keyDelete, "x|K", "<p>xK</p>"},
		{"Delete at the end of a heading", "<h3>K</h3><ul><li>x</li></ul>", "K|\n• x", keyDelete, "K|x", "<h3>Kx</h3>"},
		{"a selection over items", listDoc, "vor\n• ei|ns\n• zw|ei\nnach", keyBackspace,
			"vor\n• ei|ei\nnach", "<p>vor</p><ul><li>eiei</li></ul><p>nach</p>"},
		{"a selection from a paragraph into an item", listDoc, "v|or\n• eins\n• zw|ei\nnach", keyDelete,
			"v|ei\nnach", "<p>vei</p><p>nach</p>"},
		{"a selection from an item into a paragraph", listDoc, "vor\n• eins\n• z|wei\nna|ch", keyBackspace,
			"vor\n• eins\n• z|ch", "<p>vor</p><ul><li>eins</li><li>zch</li></ul>"},
		{"cutting over items", listDoc, "vor\n• ei|ns\n• zw|ei\nnach", keyCut,
			"vor\n• ei|ei\nnach", "<p>vor</p><ul><li>eiei</li></ul><p>nach</p>"},
		{"everything", listDoc, "|" + listText, func(e *Editor) { selectAll(e); keyBackspace(e) }, "|", ""},
		{"everything in a list", "<ul><li>eins</li><li>zwei</li></ul>", "|• eins\n• zwei",
			func(e *Editor) { selectAll(e); keyBackspace(e) }, "|", ""},
		{"cutting everything in a list", "<ul><li>eins</li><li>zwei</li></ul>", "|• eins\n• zwei",
			func(e *Editor) { selectAll(e); keyCut(e) }, "|", ""},
		{"the line before a list", listDoc, "|vor\n|• eins\n• zwei\nnach", keyBackspace,
			"• |eins\n• zwei\nnach", "<ul><li>eins</li><li>zwei</li></ul><p>nach</p>"},
		{"the word before an item's start", listDoc, "vor\n• eins\n• |zwei\nnach", func(e *Editor) { pressKey(t, e, gdk.KEY_BackSpace, gdk.ControlMask) },
			"vor\n• eins\n|zwei\nnach", "<p>vor</p><ul><li>eins</li></ul><p>zwei</p><p>nach</p>"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := shown(t, c.doc)
			warnings := catchWarnings(t)
			changes := 0
			onMain(func() {
				place(t, e, c.at)
				e.OnChange(func() { changes++ })
				before := bufferText(e)
				c.key(e)
				if got := marked(e); got != c.text {
					t.Errorf("text %q, want %q", got, c.text)
				}
				if got := e.HTML(); got != c.html {
					t.Errorf("HTML %q, want %q", got, c.html)
				}
				if changes == 0 {
					t.Error("no change told")
				}
				e.Undo()
				if got := bufferText(e); got != before || e.Changed() {
					t.Errorf("after undo %q, want %q, changed %v", got, before, e.Changed())
				}
				e.Redo()
				if got := marked(e); got != c.text {
					t.Errorf("after redo %q, want %q", got, c.text)
				}
			})
			if w := warnings(); len(w) > 0 {
				t.Errorf("GTK warned: %q", w)
			}
		})
	}
}

// A new item goes away with Backspace: first the bullet, then the line;
// each is a step to undo.
func TestGTKBackspaceRemovesANewItem(t *testing.T) {
	needGTK(t)
	e := shown(t, listDoc)
	onMain(func() {
		place(t, e, "vor\n• eins|\n• zwei\nnach")
		typeText(e, "\n")
		want := func(what, text string) {
			t.Helper()
			if got := marked(e); got != text {
				t.Errorf("%s: %q, want %q", what, got, text)
			}
		}
		want("after Enter", "vor\n• eins\n• |\n• zwei\nnach")
		keyBackspace(e)
		want("after one Backspace", "vor\n• eins\n|\n• zwei\nnach")
		keyBackspace(e)
		want("after two", "vor\n• eins|\n• zwei\nnach")
		e.Undo()
		want("after undo", "vor\n• eins\n|\n• zwei\nnach")
		e.Undo()
		want("after undo twice", "vor\n• eins\n• |\n• zwei\nnach")
	})
}

// Backspace joins an item with the line before it the second time.
func TestGTKBackspaceJoinsItems(t *testing.T) {
	needGTK(t)
	e := shown(t, listDoc)
	onMain(func() {
		place(t, e, "vor\n• eins\n• |zwei\nnach")
		keyBackspace(e)
		keyBackspace(e)
		if got, want := marked(e), "vor\n• eins|zwei\nnach"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

// Joining lines is a step of its own to undo, also when more is deleted
// right after it.
func TestGTKJoiningItemsIsAStep(t *testing.T) {
	needGTK(t)
	e := shown(t, listDoc)
	onMain(func() {
		withClock(e)
		place(t, e, "vor\n• eins|\n• zwei\nnach")
		keyDelete(e)
		keyDelete(e)
		if got, want := marked(e), "vor\n• eins|wei\nnach"; got != want {
			t.Errorf("after two Deletes: %q, want %q", got, want)
		}
		e.Undo()
		if got, want := bufferText(e), "vor\n• einszwei\nnach"; got != want {
			t.Errorf("after undo: %q, want %q", got, want)
		}
	})
}

// Whoever deletes can go on with the iterators, as GTK promises.
func TestGTKDeletingKeepsTheIterators(t *testing.T) {
	needGTK(t)
	e := shown(t, listDoc)
	warnings := catchWarnings(t)
	onMain(func() {
		start, end := e.buffer.IterAtOffset(len([]rune("vor\n• eins"))), e.buffer.IterAtOffset(len([]rune("vor\n• eins\n")))
		e.buffer.Delete(start, end)
		e.buffer.Insert(end, "X")
		if got, want := bufferText(e), "vor\n• einsXzwei\nnach"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
	if w := warnings(); len(w) > 0 {
		t.Errorf("GTK warned: %q", w)
	}
}

// The cursor never rests before or in a bullet: what is typed there is
// the item's text.
func TestGTKCursorStaysOffBullets(t *testing.T) {
	needGTK(t)
	for _, c := range []struct {
		name, at string
		keys     []func(*Editor)
		want     string
	}{
		{"Home", "vor\n• eins\n• zwei|\nnach", []func(*Editor){keyHome, typed("x")}, "vor\n• eins\n• x|zwei\nnach"},
		{"Home twice", "vor\n• eins\n• zwei|\nnach", []func(*Editor){keyHome, keyHome, typed("x")}, "vor\n• eins\n• x|zwei\nnach"},
		{"Left at the start", "vor\n• eins\n• |zwei\nnach", []func(*Editor){keyLeft, typed("x")}, "vor\n• einsx|\n• zwei\nnach"},
		{"Left to the line before the list", "vor\n• |eins\n• zwei\nnach", []func(*Editor){keyLeft}, "vor|\n• eins\n• zwei\nnach"},
		{"Right at the end", "vor\n• eins|\n• zwei\nnach", []func(*Editor){keyRight}, "vor\n• eins\n• |zwei\nnach"},
		{"Right and left", "vor\n• eins|\n• zwei\nnach", []func(*Editor){keyRight, keyLeft}, "vor\n• eins|\n• zwei\nnach"},
		{"a click on a bullet", "vor\n• eins\n•| zwei\nnach", []func(*Editor){typed("x")}, "vor\n• eins\n• x|zwei\nnach"},
		{"a click before a bullet", "vor\n• eins\n|• zwei\nnach", []func(*Editor){typed("\n")}, "vor\n• eins\n• \n• |zwei\nnach"},
		{"Shift+Home and Backspace", "vor\n• eins\n• zwei|\nnach", []func(*Editor){keyShiftHome, keyBackspace}, "vor\n• eins\n• |\nnach"},
		{"Shift+Left and Backspace", "vor\n• eins\n• |zwei\nnach", []func(*Editor){keyShiftLeft, keyBackspace}, "vor\n• eins|zwei\nnach"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := shown(t, listDoc)
			onMain(func() {
				place(t, e, c.at)
				for _, key := range c.keys {
					key(e)
				}
				if got := marked(e); got != c.want {
					t.Errorf("got %q, want %q", got, c.want)
				}
			})
		})
	}
}

// A text that starts with a list opens with the cursor in its first item;
// Left stays there, and an image put in at once goes above the list.
func TestGTKTextStartingWithAList(t *testing.T) {
	needGTK(t)
	e := shown(t, "<ul><li>eins</li></ul>")
	onMain(func() {
		if got := marked(e); got != "• |eins" {
			t.Errorf("after loading: %q", got)
		}
		keyLeft(e)
		if got := marked(e); got != "• |eins" {
			t.Errorf("after Left: %q", got)
		}
		if !e.InsertImageAtCursor(pngFile(t)) {
			t.Error("no image")
		}
	})
	if got := lines(t, e); len(got) != 2 || got[0].Kind != ImageLine || got[1].Kind != ItemLine {
		t.Errorf("image and list: %+v", got)
	}
}

// Text put in before or into a bullet belongs behind it, and a pasted
// list brings no second bullets.
func TestGTKTextPutInAtBullets(t *testing.T) {
	needGTK(t)
	for at, want := range map[int]string{0: "• xeins\n• zwei", 1: "• xeins\n• zwei"} {
		e := shown(t, "<ul><li>eins</li><li>zwei</li></ul>")
		onMain(func() {
			e.buffer.InsertInteractive(e.buffer.IterAtOffset(at), "x", true)
			if got := bufferText(e); got != want {
				t.Errorf("text dropped at %d: %q, want %q", at, got, want)
			}
		})
	}
	for _, c := range []struct{ copied, at, want string }{
		{"vor\n• ei|ns\n• zw|ei\nnach", "vor\n• eins\n• zwei|\nnach", "vor\n• eins\n• zweins\n• zw|\nnach"},
		{"vor\n|• eins\n• zwei|\nnach", "vor\n• eins\n• zwei\nnach|", "vor\n• eins\n• zwei\nnacheins\n• zwei|"},
		{"vor\n• |eins|\n• zwei\nnach", "vor|\n• eins\n• zwei\nnach", "voreins|\n• eins\n• zwei\nnach"},
		{"vor\n• eins\n• zw|ei\nna|ch", "vor|\n• eins\n• zwei\nnach", "vorei\nna|\n• eins\n• zwei\nnach"},
	} {
		e := shown(t, listDoc)
		onMain(func() {
			place(t, e, c.copied)
			e.view.Emit("copy-clipboard")
		})
		waitClipboard(t, e, strings.Split(c.copied, "|")[1])
		onMain(func() {
			place(t, e, c.at)
			e.view.Emit("paste-clipboard")
		})
		waitText(t, e, strings.ReplaceAll(c.want, "|", ""))
		onMain(func() {
			if got := marked(e); got != c.want {
				t.Errorf("pasted %q: %q, want %q", c.copied, got, c.want)
			}
			// The list marks agree with the bullets shown.
			for l, text := range strings.Split(bufferText(e), "\n") {
				if item := e.lineTag(l) == e.item; item != strings.HasPrefix(text, bullet) {
					t.Errorf("pasted %q: line %q an item: %v", c.copied, text, item)
				}
			}
			e.Undo()
			if got := bufferText(e); got != listText {
				t.Errorf("after one undo: %q", got)
			}
		})
	}
}

// Part of a heading put into other text does not make that a heading, nor
// does it stay large there; a line of its own is one, and text put into a
// heading becomes part of it. One step to undo gives everything back.
func TestGTKHeadingTextPutIntoOtherText(t *testing.T) {
	needGTK(t)
	const doc = "<h2>Titel</h2><p>vor</p><ul><li>eins</li></ul><p>nach</p>"
	const text = "Titel\nvor\n\u2022 eins\nnach"
	for _, c := range []struct {
		copied, at, want string
		headings         []int // the lines that are headings then
	}{
		{"|Titel|\nvor\n• eins\nnach", "Titel\nvor|\n• eins\nnach", "Titel\nvorTitel\n• eins\nnach", []int{0}},
		{"|Titel|\nvor\n• eins\nnach", "Titel\n|vor\n• eins\nnach", "Titel\nTitelvor\n• eins\nnach", []int{0}},
		{"T|ite|l\nvor\n• eins\nnach", "Titel\nv|or\n• eins\nnach", "Titel\nviteor\n• eins\nnach", []int{0}},
		{"|Titel|\nvor\n• eins\nnach", "Titel\nvor\n• ei|ns\nnach", "Titel\nvor\n• eiTitelns\nnach", []int{0}},
		{"Tit|el\nvo|r\n• eins\nnach", "Titel\nvor\n• eins\nna|ch", "Titel\nvor\n• eins\nnael\nvoch", []int{0}},
		{"Titel\nv|or|\n• eins\nnach", "Tit|el\nvor\n• eins\nnach", "Titorel\nvor\n• eins\nnach", []int{0}},
		{"Titel\nvor\n• |eins|\nnach", "Tit|el\nvor\n• eins\nnach", "Titeinsel\nvor\n• eins\nnach", []int{0}},
		{"|Titel|\nvor\n• eins\nnach", "Titel\n|vor|\n• eins\nnach", "Titel\nTitel\n• eins\nnach", []int{0, 1}},
	} {
		e := shown(t, doc)
		onMain(func() {
			place(t, e, c.copied)
			e.view.Emit("copy-clipboard")
		})
		waitClipboard(t, e, strings.Split(c.copied, "|")[1])
		onMain(func() {
			place(t, e, c.at)
			e.view.Emit("paste-clipboard")
		})
		waitText(t, e, c.want)
		onMain(func() {
			for l := range e.buffer.LineCount() {
				want := slices.Contains(c.headings, l)
				if got := e.lineTag(l) == e.heading; got != want {
					t.Errorf("%q pasted at %q: line %d a heading: %v, want %v", c.copied, c.at, l, got, want)
				}
				for it, end := e.lineBounds(l); it.Compare(end) < 0; it.ForwardChar() {
					if it.HasTag(e.heading) != want {
						t.Errorf("%q pasted at %q: line %d is partly a heading", c.copied, c.at, l)
						break
					}
				}
			}
			e.Undo()
			if got := bufferText(e); got != text {
				t.Errorf("after one undo: %q", got)
			}
			if e.lineTag(0) != e.heading || e.lineTag(1) != nil || e.lineTag(2) != e.item {
				t.Errorf("%q pasted at %q: after one undo the lines are of another kind", c.copied, c.at)
			}
		})
	}
}

// Text from a heading of another level put into a heading takes on that
// heading's level; on a line of its own it keeps its own.
func TestGTKHeadingTextPutIntoAnotherHeading(t *testing.T) {
	needGTK(t)
	const text = "Zwei\nDrei\nVier\nvor"
	for _, c := range []struct {
		copied, at, want string
		levels           []int // of the headings then, as read from HTML
	}{
		{"Zwei\n|Drei|\nVier\nvor", "Zwei|\nDrei\nVier\nvor", "ZweiDrei\nDrei\nVier\nvor", []int{0, 3, 4}},
		{"Zwei\n|Drei|\nVier\nvor", "|Zwei\nDrei\nVier\nvor", "DreiZwei\nDrei\nVier\nvor", []int{0, 3, 4}},
		{"Zwei\nD|re|i\nVier\nvor", "Zwei\nDrei\nVi|er\nvor", "Zwei\nDrei\nVireer\nvor", []int{0, 3, 4}},
		{"Zwei\nDrei\n|Vier|\nvor", "Zwei\n|Drei\nVier\nvor", "Zwei\nVierDrei\nVier\nvor", []int{0, 3, 4}},
		{"Zwei\n|Drei|\nVier\nvor", "Zwei\nDrei\n|Vier\nvor", "Zwei\nDrei\nDreiVier\nvor", []int{0, 3, 4}},
		{"|Zwei|\nDrei\nVier\nvor", "Zwei\nDrei|\nVier\nvor", "Zwei\nDreiZwei\nVier\nvor", []int{0, 3, 4}},
		{"Zwei\n|Drei|\nVier\nvor", "Zwei\nDrei\nVier\n|vor|", "Zwei\nDrei\nVier\nDrei", []int{0, 3, 4, 3}},
	} {
		e := shown(t, "<h2>Zwei</h2><h3>Drei</h3><h4>Vier</h4><p>vor</p>")
		onMain(func() {
			place(t, e, c.copied)
			e.view.Emit("copy-clipboard")
		})
		waitClipboard(t, e, strings.Split(c.copied, "|")[1])
		onMain(func() {
			place(t, e, c.at)
			e.view.Emit("paste-clipboard")
		})
		waitText(t, e, c.want)
		levels := func() (levels []int) {
			for _, l := range lines(t, e) {
				if l.Kind == HeadingLine {
					levels = append(levels, l.Level)
				}
			}
			return levels
		}
		if got := levels(); !slices.Equal(got, c.levels) {
			t.Errorf("%q pasted at %q: levels %v, want %v", c.copied, c.at, got, c.levels)
		}
		onMain(func() { e.Undo() })
		if got := levels(); !slices.Equal(got, []int{0, 3, 4}) {
			t.Errorf("%q pasted at %q: after one undo levels %v", c.copied, c.at, got)
		}
		onMain(func() {
			if got := bufferText(e); got != text {
				t.Errorf("after one undo: %q", got)
			}
		})
	}
}
