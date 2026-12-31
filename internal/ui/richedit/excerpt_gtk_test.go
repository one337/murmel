package richedit

import (
	"strings"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/clicktest"
	"github.com/one337/murmel/internal/ui/richtext"
)

const severalKinds = `<h2>head</h2><p><b>one</b> <a href="https://example.org/">link</a> <span style="color:#ff0000">red</span></p>` +
	`<ol><li>a<ul><li><i>b</i></li></ul></li></ol><hr/><p>end</p>`

// Formatting, levels of lists and separator lines go from one field into
// another, as one step to undo; other programs get readable text.
func TestGTKCopyIntoAnotherField(t *testing.T) {
	needGTK(t)
	for _, signal := range []string{"copy-clipboard", "cut-clipboard"} {
		from, to := shown(t, severalKinds), shown(t, "<p>x</p>")
		onMain(func() {
			from.view.Emit("select-all", true)
			from.view.Emit(signal)
			if left := from.HTML(); (left == "") != (signal == "cut-clipboard") {
				t.Errorf("%s leaves %s", signal, left)
			}
		})
		waitClipboard(t, from, "head\none link red\n1. a\n  \u25e6 b\n\nend")
		onMain(func() {
			to.view.Emit("select-all", true)
		})
		pasteIn(t, to, severalKinds)
		onMain(func() {
			to.Undo()
			if got := to.HTML(); got != "<p>x</p>" || to.CanUndo() {
				t.Errorf("taken back it is %s", got)
			}
			from.Undo()
			if got := from.HTML(); got != severalKinds {
				t.Errorf("%s taken back: %s", signal, got)
			}
		})
	}
}

// A line cut off at its start or end keeps its level; part of one line is
// only text, with its look.
func TestGTKCopyPartsOfLines(t *testing.T) {
	needGTK(t)
	const in = `<ul><li>aaa<ul><li>b<b>bb</b></li></ul></li><li>ccc</li></ul>`
	for _, c := range []struct{ copied, want string }{
		{"\u2022 a|aa\n\u25e6 bbb\n\u2022 c|cc", `<ul><li>aa<ul><li>b<b>bb</b></li></ul></li><li>c</li></ul>`},
		{"\u2022 aaa\n\u25e6 |bb|b\n\u2022 ccc", `<p>b<b>b</b></p>`},
		{"\u2022 aaa\n\u25e6 |bbb|\n\u2022 ccc", `<ul><li><ul><li>b<b>bb</b></li></ul></li></ul>`},
	} {
		from, to := shown(t, in), shown(t, "")
		onMain(func() {
			place(t, from, c.copied)
			from.view.Emit("copy-clipboard")
			to.view.Emit("paste-clipboard")
		})
		var got string
		waitOnMain(t, "the paste of "+c.copied, func() bool { got = to.HTML(); return got != "" })
		if want := HTML(Parse(c.want)); got != want {
			t.Errorf("%q pasted: %s, want %s", c.copied, got, want)
		}
	}
}

// A cell takes formatting and lists, a table as text and no images; a
// message has no images either, and a field without formatting only text.
func TestGTKPasteWhatAFieldTakes(t *testing.T) {
	needGTK(t)
	pic := HTML([]Line{{Kind: ImageLine, Image: pngFile(t)}})
	from := shown(t, `<p><b>a</b></p>`+pic+fixedTable+`<ul><li>i</li></ul>`)
	onMain(func() {
		from.view.Emit("select-all", true)
		from.view.Emit("copy-clipboard")
	})
	cell := shown(t, "<table><tr><td>x</td><td>y</td></tr></table>")
	onMain(func() {
		cell.openCellAt(cellPlace{})
		inCell(t, cell).view.Emit("select-all", true)
		inCell(t, cell).view.Emit("paste-clipboard")
	})
	var got string
	waitOnMain(t, "the paste into the cell", func() bool { got = cell.HTML(); return strings.Contains(got, "<b>a</b>") })
	if want := "<table><tr><td><p><b>a</b></p><p>Day\tTime</p><p>Thursday\teight</p><ul><li>i</li></ul></td><td>y</td></tr></table>"; got != want {
		t.Errorf("in the cell %s, want %s", got, want)
	}
	description, message, plain := shown(t, ""), shown(t, ""), shown(t, "")
	onMain(func() {
		message.imagePx = 0
		plain.SetFormatting(false)
	})
	table := strings.Replace(fixedTable, ">", ` cellspacing="0" cellpadding="4">`, 1)
	pasteIn(t, description, `<p><b>a</b></p>`+pic+table+`<ul><li>i</li></ul>`)
	pasteIn(t, message, `<p><b>a</b></p>`+table+`<ul><li>i</li></ul>`)
	pasteIn(t, plain, "<p>a</p><p><br/></p><p>Day\tTime</p><p>Thursday\teight</p><p>\u2022 i</p>")
	bare := shown(t, "")
	onMain(func() { pressKey(t, bare, gdk.KEY_V, gdk.ControlMask|gdk.ShiftMask) })
	waitOnMain(t, "the text without formatting", func() bool { got = bare.HTML(); return got != "" })
	if want := "<p>a</p><p><br/></p><p>Day\tTime</p><p>Thursday\teight</p><p>\u2022 i</p>"; got != want {
		t.Errorf("without formatting %s, want %s", got, want)
	}
}

// What another program offers as an excerpt is checked like a message, and
// if there is nothing in it the text is pasted.
func TestGTKPasteAForeignExcerpt(t *testing.T) {
	needGTK(t)
	for html, want := range map[string]string{
		`<p><b>a</b><script>x()</script><img src="file:///etc/passwd"/> <a href="javascript:x()">b</a>`: "<p><b>a</b></p><p>b</p>",
		"<script>x()</script>":            "<p>text</p>",
		strings.Repeat("<p>a</p>", 5001):  "<p>text</p>",
		"\xff\xfe\x00not even HTML<<<b>a": "",
	} {
		e := shown(t, "")
		onMain(func() {
			e.view.Clipboard().SetContent(gdk.NewContentProviderUnion([]*gdk.ContentProvider{
				gdk.NewContentProviderForBytes(richtext.ExcerptType, glib.NewBytes([]byte(html))), gdk.NewContentProviderForValue(coreglib.NewValue("text"))}))
		})
		if want != "" {
			pasteIn(t, e, want)
			continue
		}
		onMain(func() { e.view.Emit("paste-clipboard") })
		waitOnMain(t, "the paste", func() bool { return e.HTML() != "" })
	}
}

// pointAt is where the character at offset of the text is on the screen.
func pointAt(t *testing.T, e *Editor, offset int) (x, y int) {
	t.Helper()
	waitOnMain(t, "the place of the text", func() bool {
		cx, cy, ok := clicktest.Center(e.view)
		if !ok || e.view.Width() == 0 {
			return false
		}
		r := e.view.IterLocation(e.buffer.IterAtOffset(offset))
		wx, wy := e.view.BufferToWindowCoords(gtk.TextWindowWidget, r.X(), r.Y())
		x, y = cx-e.view.Width()/2+wx+2, cy-e.view.Height()/2+wy+r.Height()/2
		return r.Height() > 0
	})
	return x, y
}

// two shows two editors in one window, one below the other.
func two(t *testing.T, first, second string) (*Editor, *Editor) {
	t.Helper()
	var a, b *Editor
	var win *gtk.Window
	onMain(func() {
		a, b = New(320), New(320)
		a.LoadHTML(first)
		b.LoadHTML(second)
		box := gtk.NewBox(gtk.OrientationVertical, 0)
		for _, e := range []*Editor{a, b} {
			e.view.SetSizeRequest(-1, 120)
			box.Append(e.view)
			box.Append(e.Swatch())
		}
		win = gtk.NewWindow()
		win.SetDefaultSize(400, 300)
		win.SetChild(box)
		win.Present()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	waitOnMain(t, "the window", func() bool { return win.IsActive() })
	return a, b
}

// The middle button of the mouse pastes the selection with its formatting
// where it is pressed, in the same field and in another one.
func TestGTKMiddleClickKeepsFormatting(t *testing.T) {
	needGTK(t)
	const in = `<p><b>one</b> two</p><p>xy</p>`
	for _, same := range []bool{true, false} {
		from, to := two(t, in, "<p>xy</p>")
		target, at, want := to, 1, `<p>x<b>one</b>y</p>`
		if same {
			target, at, want = from, 9, `<p><b>one</b> two</p><p>x<b>one</b>y</p>`
		}
		onMain(func() {
			from.view.GrabFocus()
			selectRange(from, 0, 3)
			target.view.GrabFocus() // the text stays selected
		})
		x, y := pointAt(t, target, at)
		if err := clicktest.MiddleClick(x, y); err != nil {
			t.Fatal(err)
		}
		var got string
		waitOnMain(t, "the paste", func() bool {
			got = target.HTML()
			return strings.Count(got, "one") > strings.Count(in, "one")-1 && got != in
		})
		onMain(func() {
			if got != want || !from.buffer.HasSelection() {
				t.Errorf("same field %v: %s, want %s; still selected %v", same, got, want, from.buffer.HasSelection())
			}
			if target.Undo(); target.CanUndo() {
				t.Errorf("same field %v: more than one step", same)
			}
		})
	}
}

// Dragged text keeps its formatting: it is moved inside a field, as one step,
// and copied into another one.
func TestGTKDragKeepsFormatting(t *testing.T) {
	needGTK(t)
	const in = `<ul><li>a<ul><li><b>one</b></li></ul></li></ul><p>x</p><p>y</p>`
	for _, same := range []bool{true, false} {
		from, to := two(t, in, "<p>x</p><p>y</p>")
		target, at, want := to, 0, `<p>x<b>one</b></p><p>y</p>`
		if same {
			want = `<ul><li>a</li></ul><p>x</p><p>y<b>one</b></p>`
			target, at = from, len([]rune("\u2022 a\n\u25e6 one\nx\n"))
		}
		var before string
		onMain(func() {
			before = target.HTML()
			from.view.GrabFocus()
			selectRange(from, 6, 9)
		})
		x, y := pointAt(t, from, 6)
		_, toY := pointAt(t, target, at)
		if err := clicktest.Drag(x+3, y, toY); err != nil {
			t.Fatal(err)
		}
		var got string
		waitOnMain(t, "the drop", func() bool { got = target.HTML(); return got != before && strings.Contains(got, "<b>one</b>") })
		onMain(func() {
			if got != want {
				t.Errorf("same field %v: %s, want %s", same, got, want)
			}
			if n := strings.Count(from.HTML(), "one"); n != 1 {
				t.Errorf("same field %v: it is there %d times: %s", same, n, from.HTML())
			}
			if target.Undo(); target.HTML() != before || target.CanUndo() {
				t.Errorf("same field %v: taken back it is %s", same, target.HTML())
			}
		})
	}
}

// Text dropped on itself or right behind itself stays as it is, without a
// step to undo.
func TestGTKDropOnItself(t *testing.T) {
	needGTK(t)
	const in = `<p><b>one</b></p><p>two</p><p>three</p>`
	for _, end := range []int{len("one\n"), len("one\ntwo\nthree")} {
		from, _ := two(t, in, "")
		onMain(func() {
			from.view.GrabFocus()
			selectRange(from, 0, end)
		})
		x, y := pointAt(t, from, 0)
		_, toY := pointAt(t, from, len("one\n"))
		if err := clicktest.Drag(x, y, toY); err != nil {
			t.Fatal(err)
		}
		time.Sleep(300 * time.Millisecond) // nothing tells that nothing came of it
		onMain(func() {
			if from.HTML() != in || from.CanUndo() || !from.buffer.HasSelection() {
				t.Errorf("up to %d, dropped on itself: %s, a step to undo: %v, still selected: %v", end, from.HTML(), from.CanUndo(), from.buffer.HasSelection())
			}
		})
	}
}

// Text dropped from elsewhere is not taken for what is selected.
func TestGTKDropOfOtherText(t *testing.T) {
	needGTK(t)
	from, to := two(t, "<p><b>one</b></p>", "<p>x</p>")
	var other *gtk.Label
	onMain(func() {
		other = gtk.NewLabel("drag me")
		source := gtk.NewDragSource()
		source.SetContent(gdk.NewContentProviderForValue(coreglib.NewValue("other")))
		other.AddController(source)
		from.view.Parent().(*gtk.Box).Prepend(other)
		from.view.GrabFocus()
		selectRange(from, 0, 3)
	})
	var x, y int
	waitOnMain(t, "the label", func() (ok bool) { x, y, ok = clicktest.Center(other); return ok && other.Width() > 0 })
	_, toY := pointAt(t, to, 0)
	if err := clicktest.Drag(x, y, toY); err != nil {
		t.Fatal(err)
	}
	var got string
	waitOnMain(t, "the drop", func() bool { got = to.HTML(); return got != "<p>x</p>" })
	onMain(func() {
		if got != "<p>xother</p>" || from.HTML() != "<p><b>one</b></p>" {
			t.Errorf("dropped: %s, and %s is left", got, from.HTML())
		}
	})
}

// The middle button does nothing where the user has turned its pasting off.
func TestGTKMiddleClickTurnedOff(t *testing.T) {
	needGTK(t)
	from, to := two(t, "<p><b>one</b></p>", "<p>xy</p>")
	set := func(on bool) { onMain(func() { to.view.Settings().SetObjectProperty("gtk-enable-primary-paste", on) }) }
	set(false)
	defer set(true)
	onMain(func() {
		from.view.GrabFocus()
		selectRange(from, 0, 3)
	})
	x, y := pointAt(t, to, 1)
	if err := clicktest.MiddleClick(x, y); err != nil {
		t.Fatal(err)
	}
	if err := clicktest.Click(x, y); err != nil { // comes after it
		t.Fatal(err)
	}
	waitOnMain(t, "the click", func() bool { return to.view.HasFocus() })
	onMain(func() {
		if got := to.HTML(); got != "<p>xy</p>" {
			t.Errorf("pasted: %s", got)
		}
	})
}

// Pasted text has its own look, not that of the text around it, and a
// separator line takes the place of an empty item.
func TestGTKPasteBetweenOtherText(t *testing.T) {
	needGTK(t)
	for _, c := range []struct {
		copied string
		into   []Line
		at     int
		want   string
	}{
		{"<p>x</p>", Parse("<p><b>ab</b></p>"), 1, "<p><b>a</b>x<b>b</b></p>"},
		{"<hr/>", []Line{itemAt("a", 0), {Kind: ItemLine}, para("b")}, len([]rune("\u2022 a\n\u2022 ")), "<ul><li>a</li></ul><hr/><p>b</p>"},
	} {
		from, to := shown(t, c.copied), shown(t, "")
		onMain(func() {
			to.Load(c.into)
			from.view.Emit("select-all", true)
			from.view.Emit("copy-clipboard")
			to.buffer.PlaceCursor(to.buffer.IterAtOffset(c.at))
		})
		pasteIn(t, to, c.want)
	}
}
