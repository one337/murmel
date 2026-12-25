package richedit

import (
	"slices"
	"strings"

	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"

	"github.com/one337/murmel/internal/ui/richtext"
)

// GTK copies text with its marks and images, but leaves out what stands in
// it as a widget: tables, separator lines and placeholders of images. The
// editor remembers those itself and puts them back where the copied text is
// pasted into it. Other programs and fields get a table as text.

// copied is what the editor copied last.
type copied struct {
	// clip is the clipboard content it belongs to: nothing in it holds
	// once the clipboard has another.
	clip *gdk.ContentProvider
	// text is the copied text as GTK pastes it, without the bullets: they
	// come and go with the lines it gets into.
	text    []rune
	widgets []copiedWidget
	// pasting: GTK was asked to paste it and has not done so yet.
	pasting bool
	// plain is the text for others: a table as text, nothing for an image
	// or a separator line.
	plain string
}

// copiedWidget is a line that a widget stands for, before character at of
// the text.
type copiedWidget struct {
	at   int
	line Line
}

// watchClipboard follows the view's copying and pasting.
func (e *Editor) watchClipboard() {
	ws := e.self
	var next copied
	var selected bool
	before := func() {
		if e := ws.Value(); e != nil {
			next, selected = e.selection()
		}
	}
	after := func() {
		if e := ws.Value(); e != nil && selected {
			e.keepCopied(next)
		}
		next = copied{}
	}
	e.view.ConnectCutClipboard(before)
	e.view.ConnectCopyClipboard(before)
	glib.BaseObject(e.view).ConnectAfter("cut-clipboard", after)
	glib.BaseObject(e.view).ConnectAfter("copy-clipboard", after)
	e.view.ConnectPasteClipboard(func() {
		e := ws.Value()
		if e != nil {
			e.pasteNext = true
		}
		if e == nil || e.pasteAgain {
			return
		}
		if !e.formats() || e.copied.clip == nil || !glib.ObjectEq(e.view.Clipboard().Content(), e.copied.clip) {
			if e.takesHTML() {
				glib.BaseObject(e.view).StopEmission("paste-clipboard")
				e.pasteHTML()
			}
			return
		}
		if len(e.copied.text) > 0 {
			e.copied.pasting = true // GTK pastes later, see putBack
			return
		}
		glib.BaseObject(e.view).StopEmission("paste-clipboard")
		e.buffer.BeginUserAction()
		e.buffer.DeleteSelection(true, true)
		if !e.hist.inStep() {
			e.checkpoint()
		}
		at := e.buffer.IterAtMark(e.buffer.GetInsert()).Offset()
		e.insertWidgets(e.copied.widgets, []int{at})
		e.buffer.EndUserAction()
		e.view.ScrollMarkOnscreen(e.buffer.GetInsert())
	})
}

// selection is the selected text for the clipboard, false if there is none.
func (e *Editor) selection() (copied, bool) {
	var c copied
	start, end, ok := e.buffer.SelectionBounds()
	if !ok {
		return c, false
	}
	var plain strings.Builder
	for it := start; it.Compare(end) < 0; it.ForwardChar() {
		if it.ChildAnchor() != nil {
			if l := e.imageAt(it); l != nil {
				c.widgets = append(c.widgets, copiedWidget{len(c.text), *l})
				if l.Kind == FixedLine {
					plain.WriteString(strings.Trim(richtext.PlainText(l.Raw), "\n"))
				}
			}
			continue
		}
		r := rune(it.Char()) //nolint:gosec // a Unicode code point from GTK
		if it.Paintable() == nil {
			plain.WriteRune(r)
		}
		if !it.HasTag(e.bulletTag) {
			c.text = append(c.text, r)
		}
	}
	c.plain = plain.String()
	return c, true
}

// keepCopied remembers c for the text GTK has just put on the clipboard,
// and gives others the text of its tables.
func (e *Editor) keepCopied(c copied) {
	e.copied = copied{}
	clip := e.view.Clipboard()
	gtks := clip.Content()
	if len(c.widgets) == 0 || gtks == nil {
		return
	}
	c.clip = gdk.NewContentProviderUnion([]*gdk.ContentProvider{
		gdk.NewContentProviderForValue(glib.NewValue(c.plain)), gtks})
	if clip.SetContent(c.clip) {
		e.copied = c
	}
}

// putBack puts the widgets into the copied text once GTK has pasted it, as
// part of the same user action.
func (e *Editor) putBack() {
	if !e.copied.pasting || e.busy {
		return
	}
	at := e.placesOf(e.copied.text)
	if at == nil {
		return // something else was inserted
	}
	e.copied.pasting = false
	e.insertWidgets(e.copied.widgets, at)
}

// placesOf tells where each character of text, inserted just before the
// cursor, and its end are in the buffer; nil if it is not there.
func (e *Editor) placesOf(text []rune) []int {
	at := make([]int, len(text)+1)
	it := e.buffer.IterAtMark(e.buffer.GetInsert())
	at[len(text)] = it.Offset()
	for i := len(text) - 1; i >= 0; i-- {
		moved := it.BackwardChar()
		for moved && it.HasTag(e.bulletTag) {
			moved = it.BackwardChar()
		}
		if !moved || rune(it.Char()) != text[i] { //nolint:gosec // a Unicode code point from GTK
			return nil
		}
		at[i] = it.Offset()
	}
	return at
}

// insertWidgets inserts widgets into their text; at tells where its
// characters are. Each widget gets a line of its own.
func (e *Editor) insertWidgets(widgets []copiedWidget, at []int) {
	e.busy = true
	for _, w := range slices.Backward(widgets) {
		it := e.buffer.IterAtOffset(at[w.at])
		if line := it.Line(); e.hasBullet(line) && it.LineOffset() == e.markerLen(line) {
			if it.EndsLine() {
				e.clearLine(line) // empty: the widget's own
				it, _ = e.buffer.IterAtLine(line)
			} else {
				it.SetLineOffset(0) // the start of an item is that of its line
			}
		}
		if !it.StartsLine() {
			e.buffer.Insert(it, "\n")
		}
		if e.insertImage(it, w.line) && !it.EndsLine() {
			e.buffer.Insert(it, "\n")
		}
	}
	// What is typed next goes below a table, not beside it.
	if it := e.buffer.IterAtMark(e.buffer.GetInsert()); !it.StartsLine() && it.BackwardChar() && it.ChildAnchor() != nil {
		e.buffer.PlaceCursor(e.lineBelow(it.Line()))
	}
	e.renumber()
	e.busy = false
	e.notify()
}
