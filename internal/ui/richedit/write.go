package richedit

import (
	"encoding/xml"
	"regexp"
	"slices"
	"strings"
)

// lineKey is the same for lines with the same text, formatting, links and
// kind: what the editor shows of a line, and what it writes.
func lineKey(l Line) string { return HTML([]Line{l}) }

// write is the HTML of the edited lines: the pieces they still show as
// they were loaded, byte for byte, the others anew.
func (s *source) write(lines []Line) string {
	plain := HTML(lines)
	kept := s.kept(lines)
	if len(kept) == 0 && (len(lines) != 1 || len(s.lines) != 1 || s.envelope.to > s.envelope.from) {
		return plain // else it is the one line there was, a table cell's, say
	}
	want := HTML(Parse(plain))
	// An item that gets a list in it is written anew with that, if it loses
	// nothing by it: other clients show a list beside it less well.
	kept = slices.DeleteFunc(kept, func(k keeping) bool {
		p := s.pieces[k.piece]
		next := k.at + p.lines
		if lines[k.at].Kind != ItemLine || next == len(lines) || lines[next].Kind != ItemLine || lines[next].Depth <= lines[k.at].Depth ||
			lines[next].origin == p.first+p.lines+1 && lines[next].Item == s.lines[p.first+p.lines].Item {
			return false
		}
		return len(Losses(s.html[p.from:p.to])) == 0
	})
	var c counter
	numbers := make([]int, len(lines))
	for i, l := range lines {
		numbers[i] = c.number(l)
	}
	for _, inline := range []bool{true, false} {
		w := &writer{source: s, lines: lines, numbers: numbers, inline: inline}
		if out := w.write(kept); HTML(Parse(out)) == want {
			return out
		}
	}
	// Two lists of the source that are now one, or the other way round: at
	// least what is no list stays.
	kept = slices.DeleteFunc(kept, func(k keeping) bool { return lines[k.at].Kind == ItemLine })
	if len(kept) > 0 {
		w := &writer{source: s, lines: lines, numbers: numbers, inline: true}
		if out := w.write(kept); HTML(Parse(out)) == want {
			return out
		}
	}
	return plain // it would not read as what the editor shows
}

// keeping is a piece that the lines from at on still show.
type keeping struct{ piece, at int }

// kept finds the pieces that the edited lines still show, in the order of
// the lines: those whose lines all follow each other and look as they were
// loaded. Which line is which the lines say themselves (Line.origin), so
// two lines with the same text never get each other's formatting.
func (s *source) kept(lines []Line) []keeping {
	at := s.places(lines)
	var out []keeping
	for k, p := range s.pieces {
		j := at[p.first]
		for i := range p.lines {
			if at[p.first+i] < 0 || at[p.first+i] != j+i {
				j = -1
				break
			}
		}
		if j >= 0 {
			out = append(out, keeping{k, j})
		}
	}
	slices.SortFunc(out, func(a, b keeping) int { return a.at - b.at })
	return out
}

// places returns where each line of the source is among the edited ones,
// -1 if it is gone or changed. Of a copied line it is the first copy.
func (s *source) places(lines []Line) []int {
	at := make([]int, len(s.lines))
	for i := range at {
		at[i] = -1
	}
	of := make([]int, len(lines)) // the other way round
	for j, l := range lines {
		of[j] = -1
		if i := l.origin - 1; i >= 0 && i < len(at) && at[i] < 0 && lineKey(l) == lineKey(s.lines[i]) {
			at[i], of[j] = j, i
		}
	}
	// An empty line has no text to mark. It is the old one if it is still
	// next to the line it was next to.
	blank := func(j, i int) {
		if i >= 0 && i < len(at) && at[i] < 0 && of[j] < 0 && s.lines[i].empty() && lines[j].empty() {
			at[i], of[j] = j, i
		}
	}
	for j := range lines {
		if j == 0 {
			blank(j, 0)
		} else if of[j-1] >= 0 {
			blank(j, of[j-1]+1)
		}
	}
	for j := len(lines) - 2; j >= 0; j-- {
		if of[j+1] >= 0 {
			blank(j, of[j+1]-1)
		}
	}
	return at
}

// writer puts kept pieces and lines written anew together.
type writer struct {
	*source
	lines   []Line
	numbers []int // of the items
	// inline: lines that take the place of text outside of a paragraph are
	// written like it.
	inline bool
	out    strings.Builder
	in     *node // the innermost open element of the source
	kept   []keeping
	// lists are the lists around the item written last, if it was written
	// anew; fresh is the list of the source that has just begun.
	lists listWriter
	fresh *node
	// text: the last thing written is text or an image outside of a
	// paragraph; <br/> parts it from what follows.
	text bool
}

func (w *writer) write(kept []keeping) string {
	w.kept = kept
	root := w.pieces[0].in
	for root.parent != nil {
		root = root.parent
	}
	w.in = root
	// follows tells which kept pieces follow the one before as they did.
	// copied: an empty line has no HTML of its own, it only comes with the
	// pieces before and after it.
	follows, copied := make([]bool, len(kept)+1), make([]bool, len(kept))
	for n, k := range slices.Backward(kept) {
		p := w.pieces[k.piece]
		follows[n] = n > 0 && kept[n-1].piece == k.piece-1 && kept[n-1].at+w.pieces[k.piece-1].lines == k.at
		copied[n] = !p.blank || follows[n+1] && copied[n+1]
	}
	for n, k := range kept {
		copied[n] = copied[n] && (!w.pieces[k.piece].blank || follows[n] && copied[n-1])
	}
	j, last := 0, -1 // the next line, the piece before it
	for n, k := range kept {
		w.anew(j, k.at, last, k.piece)
		p := w.pieces[k.piece]
		switch {
		case !copied[n]:
			w.blank(p.in, p.inline, k.at)
		case follows[n] && copied[n-1]:
			w.out.WriteString(w.html[w.pieces[last].to:p.to])
			w.in, w.text = p.in, p.inline
		case j == 0 && k.at == 0 && k.piece == 0:
			w.out.WriteString(w.html[:p.to])
			w.in, w.text = p.in, p.inline
		case isList(p.in) && !w.within(p.in) && !w.starts(p.in, k.at):
			// Its list was cut in two.
			copied[n] = false
			for i := range p.lines {
				w.line(k.at+i, p.in, false)
			}
		default:
			w.begin()
			w.enter(p.in, false)
			w.fresh = nil
			w.part(p.inline)
			w.out.WriteString(w.html[p.from:p.to])
			w.text = p.inline
		}
		j, last = k.at+p.lines, k.piece
	}
	if j == len(w.lines) && last == len(w.pieces)-1 && w.lists.b == nil {
		w.out.WriteString(w.html[w.pieces[last].to:])
		return w.out.String()
	}
	w.anew(j, len(w.lines), last, len(w.pieces))
	w.enter(root, false)
	return w.out.String()
}

// begin writes the envelope if nothing is written yet.
func (w *writer) begin() {
	if w.out.Len() > 0 || w.envelope.to == 0 {
		return
	}
	w.out.WriteString(w.html[:w.envelope.to])
	for n := w.pieces[0].in; n != nil; n = n.parent {
		if n.parent != nil && n.inner.from <= w.envelope.to {
			w.in = n
			break
		}
	}
}

// anew writes the lines from up to to, which stand between the pieces
// before and after (-1 and len(pieces): none). The first of them takes the
// place of the first piece that is gone from there, and so on; further
// ones follow the last.
func (w *writer) anew(from, to, before, after int) {
	gone := 0
	if after > before {
		gone = after - before - 1
	}
	for j := from; j < to; j++ {
		var like piece
		switch {
		case gone > 0:
			like = w.pieces[before+1+min(j-from, gone-1)]
		case before >= 0:
			like = w.pieces[before]
		default:
			like = w.pieces[after]
		}
		in := like.in.block
		if w.lines[j].Kind == ItemLine && !isList(in) {
			// An item joins the list before it, or the one after it.
			switch {
			case j > from && w.lines[j-1].Kind == ItemLine && isList(w.in):
				in = w.in
			case j == from && before >= 0 && w.lines[max(j-1, 0)].Kind == ItemLine && isList(w.pieces[before].in.block):
				in = w.pieces[before].in.block
			case after < len(w.pieces) && isList(w.pieces[after].in.block):
				in = w.pieces[after].in.block
			}
		}
		w.line(j, in, like.inline && w.inline)
	}
}

// line writes line j anew inside in.
func (w *writer) line(j int, in *node, inline bool) {
	l := w.lines[j]
	if l.Kind == ItemLine {
		w.begin()
		in = w.listFor(in, j)
		w.enter(in, true)
		if isList(in) && l.Depth == in.list.level-1 {
			l.Restart = false // it does with the list it is in
		}
		if w.lists.b == nil {
			w.lists = listWriter{b: &w.out}
			if isList(in) {
				w.lists.outer = in.list.level
				w.lists.open = make([]openList, in.list.level)
				w.lists.open[in.list.level-1].mark = in.list.item(in.list.kind).Mark
			}
			l.Restart, l.Number = l.Numbered(), w.numbers[j]
		}
		w.lists.write(l, w.margins(j), runsHTML(l.Runs))
		w.fresh, w.text = nil, false
		return
	}
	for isList(in) {
		in = in.parent
	}
	switch {
	case l.empty():
		w.blank(in, inline, j)
	case l.Kind == ImageLine:
		w.begin()
		w.enter(in, false)
		w.part(true)
		w.out.WriteString(HTML([]Line{l}))
		w.text = true
	case l.Kind == ParaLine && inline:
		w.begin()
		w.enter(in, false)
		w.part(true)
		w.out.WriteString(runsHTML(l.Runs))
		w.text = true
	default:
		w.begin()
		w.enter(in, false)
		tag, rest, _ := strings.Cut(HTML([]Line{l}), ">")
		w.out.WriteString(tag + w.margins(j) + ">" + rest)
		w.text = false
	}
}

// margin is a distance as clients built on Qt write it.
var margin = regexp.MustCompile(`^-?[0-9.]+(px|pt|em)?$`)

// margins is the style of line j, written anew, that keeps the space above
// and below it as it was: without, clients built on Qt show another. If
// lines were added or taken away there, it gets none.
func (w *writer) margins(j int) string {
	from, to := 0, len(w.lines)           // the changed lines around it
	first, last := 0, len(w.source.lines) // and those of the source
	for _, k := range w.kept {
		p := w.pieces[k.piece]
		if k.at > j {
			to, last = k.at, p.first
			break
		}
		from, first = k.at+p.lines, p.first+p.lines
	}
	i := slices.IndexFunc(w.pieces, func(p piece) bool { return p.first == first+j-from && !p.inline && !p.blank })
	if to-from != last-first || i < 0 || w.lines[j].Kind == FixedLine {
		return ""
	}
	d := xml.NewDecoder(strings.NewReader(w.html[w.pieces[i].from:w.pieces[i].to]))
	tok, _ := d.Token()
	t, ok := tok.(xml.StartElement)
	if !ok || !blockElements[strings.ToLower(t.Name.Local)] {
		return ""
	}
	var keep []string
	for _, a := range t.Attr {
		if !strings.EqualFold(a.Name.Local, "style") {
			continue
		}
		for decl := range strings.SplitSeq(a.Value, ";") {
			name, value, _ := strings.Cut(decl, ":")
			name, value = strings.ToLower(strings.TrimSpace(name)), strings.TrimSpace(value)
			if (name == "margin-top" || name == "margin-bottom") && margin.MatchString(value) {
				keep = append(keep, name+":"+value)
			}
		}
	}
	if len(keep) == 0 {
		return ""
	}
	return ` style="` + strings.Join(keep, "; ") + `"`
}

// blank writes the empty line j: a line break of its own among text, else
// a paragraph.
func (w *writer) blank(in *node, inline bool, j int) {
	w.begin()
	w.enter(in.block, false)
	if inline && w.text && j+1 < len(w.lines) {
		w.out.WriteString("<br/>")
		return
	}
	w.out.WriteString(HTML([]Line{{}}))
	w.text = false
}

// part ends the line of text before another one.
func (w *writer) part(inline bool) {
	if inline && w.text {
		w.out.WriteString("<br/>")
	}
}

// enter closes and opens elements until in is the innermost one, and ends
// the writer's own list unless another item follows in it.
func (w *writer) enter(in *node, item bool) {
	if !item || w.in != in {
		w.lists.finish()
		w.lists.b = nil
	}
	var open []*node
	to := in
	for to.depth > w.in.depth {
		open = append(open, to)
		to = to.parent
	}
	for w.in.depth > to.depth {
		w.leave()
	}
	for w.in != to {
		w.leave()
		open = append(open, to)
		to = to.parent
	}
	for _, n := range slices.Backward(open) {
		w.out.WriteString(w.html[n.from:n.inner.from])
		w.text = w.text && !blockElements[n.name]
		w.fresh = n
	}
	w.in = in
}

// listFor is where item j goes that takes a place inside in: into that list
// or one around it if it has the same markers there, or is in a list inside
// it; else outside of them, into a list of its own.
func (w *writer) listFor(in *node, j int) *node {
	l := w.lines[j]
	for ; isList(in); in = in.parent {
		depth, own := in.list.level-1, in.list.item(in.list.kind)
		if l.Depth > depth && (in.list.start == 1 || w.within(in)) {
			return in
		}
		begins := w.fresh == in || !w.within(in)
		if l.Depth == depth && l.Mark == own.Mark && (begins && w.starts(in, j) || !begins && !l.Restart) {
			return in
		}
	}
	return in
}

// starts reports whether the list n starts with the number of item j.
func (w *writer) starts(n *node, j int) bool {
	return !w.lines[j].Numbered() || w.lines[j].Depth != n.list.level-1 || n.list.start == w.numbers[j]
}

// within reports whether n is open.
func (w *writer) within(n *node) bool {
	for in := w.in; in != nil; in = in.parent {
		if in == n {
			return true
		}
	}
	return false
}

func (w *writer) leave() {
	w.out.WriteString(w.html[w.in.inner.to:w.in.to])
	w.text = w.text && !blockElements[w.in.name]
	w.in = w.in.parent
}
