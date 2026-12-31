package richedit

import "github.com/diamondburned/gotk4/pkg/gtk/v4"

// gap is where lines are inserted: the kind of the line there and whether it has
// text before and after the place.
type gap struct {
	kind          Line // without text
	before, after bool
	// whole: the line is an image, a table or a separator line, which stays on its
	// own.
	whole bool
}

func onItsOwn(l Line) bool { return l.Kind == ImageLine || l.Kind == FixedLine }

// fit gives lines the kinds they have once they are inserted in g. The first joins the text
// before the place and the last the text after it; images, tables and
// separator lines join nothing, so an empty line is added next to them.
// Paragraphs become items in a list, and items go as far in as the list there.
func (g gap) fit(lines []Line) []Line {
	n := len(lines)
	if n == 0 {
		return nil
	}
	out := make([]Line, 0, n+2)
	if g.before && (g.whole || onItsOwn(lines[0])) {
		out = append(out, Line{})
	}
	out = append(out, lines...)
	if last := out[len(out)-1]; g.after && (onItsOwn(last) || g.whole && len(last.Runs) > 0) {
		out = append(out, Line{})
	}

	n = len(out)
	next := g.kind // of a further line there
	next.Restart, next.Number = false, 0
	inList := g.kind.Kind == ItemLine
	shift, first := 0, true
	for i := range out {
		l := &out[i]
		if onItsOwn(*l) {
			continue
		}
		take := func(kind Line) { l.Kind, l.Level, l.Item = kind.Kind, kind.Level, kind.Item }
		if l.Kind == ItemLine && first {
			first = false
			if inList {
				shift = g.kind.Depth - l.Depth
			}
		}
		empty := len(l.Runs) == 0
		switch {
		case i == 0 && g.before, n == 1 && (g.after || l.Kind == ParaLine):
			take(g.kind)
		case i == n-1 && g.after && l.Kind == ParaLine && empty:
			// The rest of the line there, which goes on below.
			switch {
			case !g.before:
				take(g.kind)
			case inList:
				take(next)
			}
		case inList && l.Kind == ParaLine:
			if i == 0 {
				take(g.kind)
			} else {
				take(next)
			}
		case l.Kind == ItemLine:
			l.Depth = min(max(l.Depth+shift, 0), maxItemDepth)
		}
	}
	return out
}

// insertLines inserts lines at it, as part of the step of the user action
// under way, and returns where they end.
func (e *Editor) insertLines(it *gtk.TextIter, lines []Line) *gtk.TextIter {
	if len(lines) == 0 {
		return it
	}
	if !e.hist.inStep() {
		e.checkpoint()
	}
	e.hist.group = noGroup
	e.replaced = nil
	line := it.Line()
	kind, _ := e.readLine(line, it, it)
	g := gap{kind: kind, whole: e.isImageLine(line), before: !e.textBefore(it), after: !it.EndsLine()}
	lines = g.fit(lines)

	e.busy = true
	// Behind what is inserted at it.
	at := e.buffer.CreateMark("", it, false)
	for i, l := range lines {
		it := e.buffer.IterAtMark(at)
		if i > 0 {
			e.buffer.Insert(it, "\n")
		}
		if onItsOwn(l) {
			e.insertImage(it, l)
		} else {
			e.insertRuns(it, l)
		}
	}
	for i, l := range lines {
		if e.isImageLine(line + i) {
			e.setKind(line+i, lineKind{})
			continue
		}
		switch l.Kind {
		case HeadingLine:
			e.setKind(line+i, lineKind{tag: e.heading, level: l.Level})
		case ItemLine:
			e.setKind(line+i, lineKind{tag: e.item, item: l.Item})
		default:
			e.setKind(line+i, lineKind{})
		}
	}
	e.renumber()
	end := e.buffer.IterAtMark(at)
	e.buffer.DeleteMark(at)
	// What is typed next goes below a table, not beside it.
	if onItsOwn(lines[len(lines)-1]) {
		end = e.lineBelow(end.Line())
	}
	e.busy = false
	e.notify()
	return end
}
