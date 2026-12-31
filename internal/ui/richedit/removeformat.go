package richedit

import (
	"iter"
	"slices"
	"sort"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// RemoveFormat makes the selected text (or the paragraph at the cursor)
// plain, as one step: its look goes, and headings become paragraphs. Lists,
// links, tables and images stay.
func (e *Editor) RemoveFormat() {
	start, end := e.formatRange()
	lines := slices.Collect(e.formatted(start, end))
	if len(lines) > 0 {
		e.checkpoint()
		e.busy = true
		for _, l := range lines {
			from, to := e.within(l, start, end)
			e.clearFormat(from, to)
			// No longer the line that was loaded: formatting the editor does
			// not know goes with that.
			for _, pair := range e.originTags {
				e.buffer.RemoveTag(pair[0], from, to)
				e.buffer.RemoveTag(pair[1], from, to)
			}
			from, to = e.lineRange(l)
			e.buffer.RemoveTag(e.heading, from, to)
			e.removeLevels(from, to)
		}
		e.busy = false
		e.notify()
	}
	e.syncButtons()
}

// canRemoveFormat reports whether RemoveFormat has something to do.
func (e *Editor) canRemoveFormat() bool {
	if !e.formats() {
		return false
	}
	for range e.formatted(e.formatRange()) {
		return true
	}
	return false
}

// formatRange is the text RemoveFormat is for.
func (e *Editor) formatRange() (start, end *gtk.TextIter) {
	if start, end, ok := e.buffer.SelectionBounds(); ok {
		return start, end
	}
	return e.lineBounds(e.buffer.IterAtMark(e.buffer.GetInsert()).Line())
}

// within is the part of line between start and end.
func (e *Editor) within(line int, start, end *gtk.TextIter) (from, to *gtk.TextIter) {
	from, to = e.lineBounds(line)
	if from.Compare(start) < 0 {
		from = start.Copy()
	}
	if to.Compare(end) > 0 {
		to = end.Copy()
	}
	return from, to
}

// formatted yields the lines with formatting between start and end.
func (e *Editor) formatted(start, end *gtk.TextIter) iter.Seq[int] {
	return func(yield func(int) bool) {
		for l := start.Line(); l <= end.Line(); l++ {
			from, to := e.within(l, start, end)
			if from.Compare(to) == 0 {
				continue
			}
			if (e.lineTag(l) == e.heading || e.hasFormat(from, to) || e.src.hidesFormat(e.lineOrigin(l))) && !yield(l) {
				return
			}
		}
	}
}

// hasFormat reports whether text between from and to has formatting the
// editor knows.
func (e *Editor) hasFormat(from, to *gtk.TextIter) bool {
	for it := from.Copy(); it.Compare(to) < 0; {
		if f, _ := e.formatAt(it); f != (Format{}) {
			return true
		}
		if !it.ForwardToTagToggle(nil) {
			break
		}
	}
	return false
}

// hidesFormat reports whether the loaded line origin (Line.origin) has a
// font or a background, which the editor does not show.
func (s *source) hidesFormat(origin int) bool {
	if s == nil || origin == 0 {
		return false
	}
	i := sort.Search(len(s.pieces), func(i int) bool { return s.pieces[i].first+s.pieces[i].lines >= origin })
	if i == len(s.pieces) {
		return false
	}
	return slices.ContainsFunc(Losses(s.html[s.pieces[i].from:s.pieces[i].to]), func(l Loss) bool { return l == LostBackgrounds || l == LostFonts })
}
