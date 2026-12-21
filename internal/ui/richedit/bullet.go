package richedit

import (
	"math/bits"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// A list item's bullet is text at the start of its line, marked with
// bulletTag. It belongs to the line, not to the text the user edits: the
// cursor never rests before or in it, and a deletion that touches it takes
// all of it, which makes the item a paragraph. So Backspace at the start
// of an item removes the bullet first, and joins the line with the one
// before it the second time.

const bullet = "• "

var bulletLen = utf8.RuneCountInString(bullet)

// deletion is a deletion under way: what its line becomes.
type deletion struct {
	active bool
	line   int
	// set: the deletion joins lines or takes from a bullet, and the line
	// becomes kind, a heading of level level.
	set   bool
	kind  *gtk.TextTag
	level int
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
	if d.kind = e.lineTag(from); d.kind == e.heading {
		d.level = e.headingLevel(from)
	}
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
		e.setKind(d.line, d.kind, d.level)
		if e.buffer.CharCount() != before {
			// The next Backspace is a step of its own to undo.
			e.hist.group = noGroup
		}
	}
	e.keepOffBullet()
}

// setKind makes line a heading, an item or (nil) a paragraph, whatever its
// parts were.
func (e *Editor) setKind(line int, kind *gtk.TextTag, level int) {
	e.stripBullets(line, kind == e.item)
	start, end := e.lineRange(line)
	e.buffer.RemoveTag(e.heading, start, end)
	e.removeLevels(start, end)
	e.buffer.RemoveTag(e.item, start, end)
	switch kind {
	case e.item:
		e.makeItem(line)
	case e.heading:
		e.buffer.ApplyTag(e.heading, start, end)
		if level != 0 {
			e.buffer.ApplyTag(e.levels[level], start, end)
		}
	}
}

// hasBullet reports whether line starts with a whole bullet.
func (e *Editor) hasBullet(line int) bool {
	it, end := e.lineBounds(line)
	for _, r := range bullet {
		if it.Compare(end) >= 0 || !it.HasTag(e.bulletTag) || rune(it.Char()) != r { //nolint:gosec // a Unicode code point from GTK
			return false
		}
		it.ForwardChar()
	}
	return true
}

// stripBullets takes what there is of bullets out of line; with keep, a
// whole one at its start stays.
func (e *Editor) stripBullets(line int, keep bool) {
	it, _ := e.lineBounds(line)
	if keep && e.hasBullet(line) {
		it.ForwardChars(bulletLen)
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
func (e *Editor) kindBefore(it *gtk.TextIter) *gtk.TextTag {
	if it.StartsLine() {
		return e.lineTag(it.Line())
	}
	start, _ := e.lineBounds(it.Line())
	switch {
	case start.HasTag(e.heading):
		return e.heading
	case start.HasTag(e.item):
		return e.item
	}
	return nil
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
	e.keepOffBullet()
	e.busy = false
	if changed {
		e.notify()
	}
}

// tidyLine does so for one line; it reports whether there was need to.
func (e *Editor) tidyLine(line int) bool {
	whole := e.hasBullet(line)
	it, end := e.lineBounds(line)
	item := whole || it.HasTag(e.bulletTag)
	if whole {
		it.ForwardChars(bulletLen)
	}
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
		e.setKind(line, e.item, 0)
	case heading && !other:
		e.setKind(line, e.heading, levelOf(all))
	default:
		e.setKind(line, nil, 0)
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
	if it.LineOffset() >= bulletLen || !e.hasBullet(it.Line()) {
		return 0, false
	}
	return it.Offset() - it.LineOffset() + bulletLen, true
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
		to -= bulletLen + 1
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
	if !e.editable() || e.buffer.HasSelection() || it.LineOffset() != bulletLen || !e.hasBullet(it.Line()) {
		return false
	}
	start := it.Copy()
	start.BackwardChars(bulletLen)
	e.buffer.BeginUserAction()
	e.buffer.Delete(start, it)
	e.buffer.EndUserAction()
	return true
}
