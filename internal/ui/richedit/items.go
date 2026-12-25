package richedit

import (
	"fmt"
	"slices"
	"strings"

	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/imagerefusal"
	"github.com/one337/murmel/internal/ui/richtext"
)

// itemIndent is how far in the text of an item starts that is in one list
// only (px); its marker stands before that.
const itemIndent = 22

// maxMoveDepth is the deepest that indenting takes an item: further in
// Murmel shows no difference.
const maxMoveDepth = richtext.MaxListIndent - 1

// itemTags say what Item says of a line, on all of it.
type itemTags struct {
	depths map[int]*gtk.TextTag
	marks  map[string]*gtk.TextTag
	starts map[int]*gtk.TextTag // on the first item of a list with Restart
	// hangs put the text in its place, and the marker before it.
	hangs map[hang]*gtk.TextTag
	// sets is what a tag stands for.
	sets map[uintptr]func(*Item)
}

// hang is where a marker starts and how wide it is (px).
type hang struct{ at, width int }

func (e *Editor) newItemTags() {
	e.itemTags = itemTags{map[int]*gtk.TextTag{}, map[string]*gtk.TextTag{}, map[int]*gtk.TextTag{}, map[hang]*gtk.TextTag{}, map[uintptr]func(*Item){}}
}

// tagOf is the tag for k in tags, made if it is new; it stands for what sets
// does.
func tagOf[K comparable](e *Editor, tags map[K]*gtk.TextTag, k K, sets func(*Item)) *gtk.TextTag {
	t := tags[k]
	if t == nil {
		t = gtk.NewTextTag("")
		e.buffer.TagTable().Add(t)
		tags[k] = t
		if sets != nil {
			e.itemTags.sets[key(t)] = sets
		}
	}
	return t
}

// untagItem takes the marks of an item off the text from start to end.
func (e *Editor) untagItem(start, end *gtk.TextIter) {
	e.buffer.RemoveTag(e.item, start, end)
	for _, tags := range []map[int]*gtk.TextTag{e.itemTags.depths, e.itemTags.starts} {
		for _, t := range tags {
			e.buffer.RemoveTag(t, start, end)
		}
	}
	for _, t := range e.itemTags.hangs {
		e.buffer.RemoveTag(t, start, end)
	}
	for _, t := range e.itemTags.marks {
		e.buffer.RemoveTag(t, start, end)
	}
}

// tagItem marks line, which has a marker, as the item i.
func (e *Editor) tagItem(line int, i Item) {
	start, end := e.lineRange(line)
	e.untagItem(start, end)
	e.buffer.ApplyTag(e.item, start, end)
	e.buffer.ApplyTag(tagOf(e, e.itemTags.depths, i.Depth, func(to *Item) { to.Depth = i.Depth }), start, end)
	if i.Mark != "" {
		e.buffer.ApplyTag(tagOf(e, e.itemTags.marks, i.Mark, func(to *Item) { to.Mark = i.Mark }), start, end)
	}
	if i.Restart {
		e.buffer.ApplyTag(tagOf(e, e.itemTags.starts, i.Number, func(to *Item) { to.Restart, to.Number = true, i.Number }), start, end)
	}
}

// itemAt is what the marks at it say of the item there.
func (e *Editor) itemAt(it *gtk.TextIter) (i Item) {
	for _, t := range it.Tags() {
		if set := e.itemTags.sets[key(t)]; set != nil {
			set(&i)
		}
	}
	return i
}

// itemOf is the item that line is; ok is false if it is none.
func (e *Editor) itemOf(line int) (i Item, ok bool) {
	it, end := e.lineBounds(line)
	for ; it.Compare(end) < 0; it.ForwardChar() {
		if it.HasTag(e.item) {
			return e.itemAt(it), true
		}
	}
	return Item{}, false
}

// renumber puts the markers right after items came, went or changed.
func (e *Editor) renumber() {
	if e.listIn {
		return // in the middle of a paste: tidyPasted does it
	}
	var c counter
	widths := map[string]int{}
	var list []placed // the items up to here that follow each other
	place := func() {
		// Numbers with many digits move the text of the whole list.
		text := itemIndent
		for _, p := range list {
			text = max(text, p.width-p.in)
		}
		for _, p := range list {
			e.hang(p.line, hang{e.view.LeftMargin() + text + p.in - p.width, p.width})
		}
		list = list[:0]
	}
	for l := range e.buffer.LineCount() {
		start, _ := e.buffer.IterAtLine(l)
		if !start.HasTag(e.item) {
			c.number(Line{})
			place()
			continue
		}
		i := e.itemAt(start)
		want := i.Marker(c.number(Line{Kind: ItemLine, Item: i})) + " "
		end := start.Copy()
		end.ForwardChars(e.markerLen(l))
		if have := e.buffer.Text(start, end, true); have != want {
			if have != "" {
				e.buffer.Delete(start, end)
			}
			e.insertMarker(l, want)
			e.tagItem(l, i)
		}
		w, ok := widths[want]
		if !ok {
			w, _ = e.view.CreatePangoLayout(want).PixelSize()
			widths[want] = w
		}
		list = append(list, placed{l, richtext.ListIndent * min(i.Depth, maxMoveDepth), w})
	}
	place()
}

// placed is an item on its way to its place: how far its list is in, and
// how wide its marker is (px).
type placed struct{ line, in, width int }

// hang puts line, an item, in its place.
func (e *Editor) hang(line int, at hang) {
	tag := e.itemTags.hangs[at]
	if tag == nil {
		tag = tagOf(e, e.itemTags.hangs, at, nil)
		// In a text view the lines after the first are further in by a
		// negative indent.
		glib.BaseObject(tag).SetObjectProperty("left-margin", at.at)
		glib.BaseObject(tag).SetObjectProperty("indent", -at.width)
	}
	if start, end := e.lineRange(line); !start.HasTag(tag) {
		for _, t := range e.itemTags.hangs {
			e.buffer.RemoveTag(t, start, end)
		}
		e.buffer.ApplyTag(tag, start, end)
	}
}

// insertMarker puts text at the start of line as its marker.
func (e *Editor) insertMarker(line int, text string) {
	start, _ := e.buffer.IterAtLine(line)
	off := start.Offset()
	e.buffer.Insert(start, text)
	start, end := e.buffer.IterAtOffset(off), e.buffer.IterAtOffset(off+len([]rune(text)))
	e.buffer.RemoveAllTags(start, end)
	e.buffer.ApplyTag(e.bulletTag, start, end)
}

// makeItem makes line the item i; renumber gives it its number.
func (e *Editor) makeItem(line int, i Item) {
	if !e.hasBullet(line) {
		e.insertMarker(line, i.Marker(1)+" ")
	}
	start, end := e.lineRange(line)
	e.buffer.RemoveTag(e.heading, start, end)
	e.removeLevels(start, end)
	e.tagItem(line, i)
}

// markAt is the mark an item gets in line at depth: that of the item before
// it in the same list, if like allows it, else the usual one.
func (e *Editor) markAt(line, depth int, numbered bool, like func(Item) bool) string {
	for l := line - 1; l >= 0; l-- {
		i, ok := e.itemOf(l)
		if !ok || i.Depth < depth {
			break
		}
		if i.Depth == depth {
			if like(i) {
				return i.Mark
			}
			break
		}
	}
	if numbered {
		return []string{"decimal", "lower-alpha", "lower-roman"}[depth%3]
	}
	return ""
}

// ToggleList makes the selected lines (or the cursor's line) items with a
// bullet, or paragraphs again if they all are.
func (e *Editor) ToggleList() { e.toggleItems(false) }

// ToggleNumbers makes the selected lines (or the cursor's line) items with a
// number, or paragraphs again if they all are.
func (e *Editor) ToggleNumbers() { e.toggleItems(true) }

func (e *Editor) toggleItems(numbered bool) {
	all := e.allItems(numbered)
	like := func(i Item) bool { return i.Numbered() == numbered }
	e.changeLines(func(l int) {
		i, _ := e.itemOf(l)
		if e.clearLine(l); !all {
			e.makeItem(l, Item{Depth: i.Depth, Mark: e.markAt(l, i.Depth, numbered, like)})
		}
	})
}

// allItems reports whether every selected line (or the cursor's line) is an
// item, with a number or without.
func (e *Editor) allItems(numbered bool) bool {
	first, last := e.selectedLines()
	for l := first; l <= last; l++ {
		if i, ok := e.itemOf(l); !ok || i.Numbered() != numbered {
			return false
		}
	}
	return true
}

// moving are the lines that MoveItems changes: the selected items with the
// lists in the last one; ok is false if it can do nothing. An item gets into
// a list inside the item before it.
func (e *Editor) moving(by int) (first, last int, ok bool) {
	first, last = e.selectedLines()
	var depths []int
	for l := first; l <= last; l++ {
		i, ok := e.itemOf(l)
		if !ok {
			return 0, 0, false
		}
		depths = append(depths, i.Depth)
	}
	if by < 0 {
		ok = slices.Max(depths) > 0
	} else if first > 0 {
		before, item := e.itemOf(first - 1)
		ok = item && before.Depth >= depths[0] && slices.Max(depths) < maxMoveDepth
	}
	for ; last+1 < e.buffer.LineCount(); last++ {
		if i, item := e.itemOf(last + 1); !item || i.Depth <= depths[len(depths)-1] {
			break
		}
	}
	return first, last, ok
}

// canMove reports whether MoveItems does something.
func (e *Editor) canMove(by int) bool {
	_, _, ok := e.moving(by)
	return ok && e.formats()
}

// MoveItems moves the selected items (or the cursor's one) into the list
// inside (1) or the one around (-1); it reports false if they are none or
// cannot go there.
func (e *Editor) MoveItems(by int) bool {
	first, last, ok := e.moving(by)
	if !ok || !e.formats() {
		return false
	}
	e.checkpoint()
	e.busy = true
	for l := first; l <= last; l++ {
		i, _ := e.itemOf(l)
		if depth := min(max(i.Depth+by, 0), maxItemDepth); depth != i.Depth {
			e.makeItem(l, Item{Depth: depth, Mark: e.markAt(l, depth, i.Numbered(), func(Item) bool { return true })})
		}
	}
	e.renumber()
	e.busy = false
	e.notify()
	e.sayLevel(first)
	return true
}

// sayLevel tells screen readers where the item in line is now.
func (e *Editor) sayLevel(line int) {
	i, _ := e.itemOf(line)
	start, _ := e.lineBounds(line)
	end := start.Copy()
	end.ForwardChars(e.markerLen(line))
	// TRANSLATORS: Said by screen readers when a list item was indented: its
	// level (1 is the outermost list) and its number or bullet.
	imagerefusal.Announce(e.view, fmt.Sprintf(i18n.Tr("Level %d, %s"), i.Depth+1, strings.TrimSpace(e.buffer.Text(start, end, true))))
}

// selectedLines are the lines of the selection, or the cursor's.
func (e *Editor) selectedLines() (first, last int) {
	start, end, ok := e.buffer.SelectionBounds()
	if !ok {
		l := e.buffer.IterAtMark(e.buffer.GetInsert()).Line()
		return l, l
	}
	return start.Line(), end.Line()
}
