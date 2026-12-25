package richedit

import (
	"math/bits"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// A list item's marker, a bullet or a number, is text at the start of its
// line, marked with bulletTag; it ends with its only space. It belongs to the
// line, not to the text the user edits: the cursor never rests before or in
// it, and a deletion that touches it takes all of it, which makes the item a
// paragraph. So Backspace at the start of an item removes the bullet first,
// and joins the line with the one before it the second time.

// lineKind is what a line is: a heading of level level, the item item, or
// (no tag) a paragraph.
type lineKind struct {
	tag   *gtk.TextTag
	level int
	item  Item
}

// deletion is a deletion under way: what its line becomes.
type deletion struct {
	active bool
	line   int
	// set: the deletion joins lines or takes from a bullet, and the line
	// becomes kind.
	set  bool
	kind lineKind
}

// planDelete notes what the line becomes once the text between start and
// end is gone. Joined lines become what the first one is, unless nothing
// of it stays: an empty line, say, goes without a trace.
func (e *Editor) planDelete(start, end *gtk.TextIter) {
	e.deleting = deletion{active: true, line: start.Line()}
	d := &e.deleting
	if start.Line() == end.Line() {
		for it := start.Copy(); it.Compare(end) < 0; it.ForwardChar() {
			if it.HasTag(e.bulletTag) {
				d.set = true
				return
			}
		}
		return
	}
	d.set = true
	from := start.Line()
	if start.StartsLine() {
		if end.EndsLine() {
			return // nothing is left of either line
		}
		from = end.Line()
	}
	d.kind = e.kindOf(from)
}

// afterDelete gives the line of the deletion its kind and takes stray
// bullets out of it.
func (e *Editor) afterDelete() {
	d := e.deleting
	e.deleting = deletion{}
	e.busy = true
	defer func() { e.busy = false }()
	if d.set {
		before := e.buffer.CharCount()
		e.setKind(d.line, d.kind)
		if e.buffer.CharCount() != before {
			// The next Backspace is a step of its own to undo.
			e.hist.group = noGroup
		}
		e.renumber()
	}
	e.keepOffBullet()
}

// kindOf is what line is.
func (e *Editor) kindOf(line int) lineKind {
	switch e.lineTag(line) {
	case e.heading:
		return lineKind{tag: e.heading, level: e.headingLevel(line)}
	case e.item:
		i, _ := e.itemOf(line)
		return lineKind{tag: e.item, item: i}
	}
	return lineKind{}
}

// setKind makes line that kind, whatever its parts were.
func (e *Editor) setKind(line int, kind lineKind) {
	e.stripBullets(line, kind.tag == e.item)
	start, end := e.lineRange(line)
	e.buffer.RemoveTag(e.heading, start, end)
	e.removeLevels(start, end)
	e.untagItem(start, end)
	switch kind.tag {
	case e.item:
		e.makeItem(line, kind.item)
	case e.heading:
		e.buffer.ApplyTag(e.heading, start, end)
		if kind.level != 0 {
			e.buffer.ApplyTag(e.levels[kind.level], start, end)
		}
	}
}

// hasBullet reports whether line starts with a whole marker.
func (e *Editor) hasBullet(line int) bool { return e.markerLen(line) > 0 }

// markerLen is how many characters the marker of line has, 0 if it starts
// with no whole one.
func (e *Editor) markerLen(line int) int {
	it, end := e.lineBounds(line)
	for n := 1; it.Compare(end) < 0 && it.HasTag(e.bulletTag); n++ {
		if it.Char() == ' ' {
			return n
		}
		it.ForwardChar()
	}
	return 0
}

// stripBullets takes what there is of bullets out of line; with keep, a
// whole one at its start stays.
func (e *Editor) stripBullets(line int, keep bool) {
	it, _ := e.lineBounds(line)
	if keep {
		it.ForwardChars(e.markerLen(line))
	}
	for !it.EndsLine() {
		next := it.Copy()
		next.ForwardChar()
		if it.HasTag(e.bulletTag) {
			e.buffer.Delete(it, next) // it is where the text was
		} else {
			it = next
		}
	}
}

// kindBefore is the kind of the line text was put into at it: what the
// line is at its start, as pasted text may bring marks of its own.
func (e *Editor) kindBefore(it *gtk.TextIter) lineKind {
	if it.StartsLine() {
		return e.kindOf(it.Line())
	}
	start, _ := e.lineBounds(it.Line())
	switch {
	case start.HasTag(e.heading):
		return lineKind{tag: e.heading}
	case start.HasTag(e.item):
		return lineKind{tag: e.item, item: e.itemAt(start)}
	}
	return lineKind{}
}

// tidyPasted puts the line marks right once the user action that may have
// brought some in is over: GTK pastes text with its marks, also parts of
// items and headings. A line is an item if it starts with a bullet, and
// has no other; it is a heading if all of it is one, of the level all of it
// has: text put into a heading has the heading's level besides its own
// (afterInsert).
func (e *Editor) tidyPasted() {
	if !e.listIn || e.busy {
		return
	}
	e.listIn = false
	e.busy = true
	changed := false
	for l := range e.buffer.LineCount() {
		if e.tidyLine(l) {
			changed = true
		}
	}
	e.renumber()
	e.keepOffBullet()
	e.busy = false
	if changed {
		e.notify()
	}
}

// tidyLine does so for one line; it reports whether there was need to.
func (e *Editor) tidyLine(line int) bool {
	n := e.markerLen(line)
	whole := n > 0
	it, end := e.lineBounds(line)
	item, as := whole || it.HasTag(e.bulletTag), e.itemAt(it)
	it.ForwardChars(n)
	stray, heading, other := false, false, false
	all, some := ^0, 0 // the levels all and some of the heading text is marked with
	for ; it.Compare(end) < 0; it.ForwardChar() {
		if it.HasTag(e.bulletTag) {
			stray = true
			continue
		}
		stray = stray || !whole && it.HasTag(e.item)
		if !it.HasTag(e.heading) {
			other = true
			continue
		}
		heading = true
		marks := e.levelMarks(it)
		all, some = all&marks, some|marks
	}
	if heading && !other && !item && all != some {
		stray = true // the levels of what was put in
	}
	if !stray && (!heading || !item && !other) {
		return false
	}
	switch {
	case item:
		e.setKind(line, lineKind{tag: e.item, item: as})
	case heading && !other:
		e.setKind(line, lineKind{tag: e.heading, level: levelOf(all)})
	default:
		e.setKind(line, lineKind{})
	}
	return true
}

// levelMarks are the heading levels marked at it, as bits.
func (e *Editor) levelMarks(it *gtk.TextIter) (marks int) {
	for l, tag := range e.levels {
		if tag != nil && it.HasTag(tag) {
			marks |= 1 << l
		}
	}
	return marks
}

// levelOf is the first level in marks, 0 if there is none.
func levelOf(marks int) int {
	if marks == 0 {
		return 0
	}
	return bits.TrailingZeros(uint(marks))
}

// bulletEnd is the offset behind the bullet of it's line; ok is false if it
// is not before or in one.
func (e *Editor) bulletEnd(it *gtk.TextIter) (offset int, ok bool) {
	n := e.markerLen(it.Line())
	if it.LineOffset() >= n {
		return 0, false
	}
	return it.Offset() - it.LineOffset() + n, true
}

// keepOffBullet moves the cursor out of a bullet: behind it, or, when it
// came there by a step back from the start of the item, to the end of the
// line before.
func (e *Editor) keepOffBullet() {
	back := e.stepFrom
	e.stepFrom = -1
	ins := e.buffer.IterAtMark(e.buffer.GetInsert())
	to, ok := e.bulletEnd(ins)
	if !ok {
		return
	}
	bound := e.buffer.IterAtMark(e.buffer.SelectionBound())
	if ins.IsStart() && bound.IsEnd() {
		return // everything is selected, the first bullet too
	}
	if back == to && ins.Line() > 0 {
		to -= e.markerLen(ins.Line()) + 1
	}
	it := e.buffer.IterAtOffset(to)
	if ins.Equal(bound) {
		e.buffer.PlaceCursor(it)
	} else {
		e.buffer.MoveMark(e.buffer.GetInsert(), it)
	}
}

// backspaceItem makes the item the cursor is at the start of a paragraph;
// it reports false if the cursor is elsewhere or text is selected.
func (e *Editor) backspaceItem() bool {
	it := e.buffer.IterAtMark(e.buffer.GetInsert())
	n := e.markerLen(it.Line())
	if !e.editable() || e.buffer.HasSelection() || n == 0 || it.LineOffset() != n {
		return false
	}
	start := it.Copy()
	start.BackwardChars(n)
	e.buffer.BeginUserAction()
	e.buffer.Delete(start, it)
	e.buffer.EndUserAction()
	return true
}
