package richedit

import (
	"time"
	"unicode"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The history keeps at most historySteps states to go back to, and at
// most historyText characters of text over all of them; beyond either
// limit the oldest states go. Images do not count: a state shares the
// image data with the text and with the other states.
const (
	historySteps = 100
	historyText  = 2 << 20
)

// groupPause ends a group of typed or deleted characters: input after a
// longer pause is a step of its own.
const groupPause = time.Second

// state is the text at one point of the history, line by line as the
// buffer has it, with the selection (insert and bound as offsets).
type state struct {
	lines         []Line
	insert, bound int
	size          int // characters of text, for historyText
	// cell is the table cell being edited, nil for none.
	cell *cellPlace
}

// groupKind is the kind of input the current step collects.
type groupKind uint8

const (
	noGroup groupKind = iota
	typingGroup
	deletingGroup
)

// history is the editor's own undo and redo history. GTK's history of the
// text view records neither formatting nor images, so the editor keeps
// whole states instead.
type history struct {
	undo, redo []state
	group      groupKind
	// groupEnd is where the group's next input continues; groupSpace
	// tells that its last typed character ended a word.
	groupEnd   int
	groupSpace bool
	groupAt    time.Time
	now        func() time.Time
	// actions counts the user actions the buffer is in (a paste, a
	// typed character in place of a selection); actionStep tells that the
	// outermost one has recorded its step: everything it changes is that
	// one step.
	actions    int
	actionStep bool
}

// state reads the buffer as it is: one line per buffer line, also empty
// ones and empty list items, so that loading it gives the same buffer.
func (e *Editor) state() state {
	s := state{}
	for l := 0; l < e.buffer.LineCount(); l++ {
		start, end := e.lineBounds(l)
		if img := e.imageAt(start); img != nil {
			s.lines = append(s.lines, *img)
			continue
		}
		line, n := e.readLine(l, start, end)
		s.lines = append(s.lines, line)
		s.size += n
	}
	ins := e.buffer.IterAtMark(e.buffer.GetInsert())
	bound := e.buffer.IterAtMark(e.buffer.SelectionBound())
	s.insert, s.bound = ins.Offset(), bound.Offset()
	s.cell = e.place()
	return s
}

// readLine is the line l with the text from start to end, which has size
// characters.
func (e *Editor) readLine(l int, start, end *gtk.TextIter) (line Line, size int) {
	line.origin = e.lineOrigin(l)
	switch e.lineTag(l) {
	case e.heading:
		line.Kind = HeadingLine
		line.Level = e.headingLevel(l)
	case e.item:
		line.Kind = ItemLine
		line.Item, _ = e.itemOf(l)
	}
	var cur Run
	var text []rune
	flush := func() {
		if len(text) > 0 {
			cur.Text = string(text)
			line.Runs = append(line.Runs, cur)
			size += len(text)
			text = text[:0]
		}
	}
	for it := start.Copy(); it.Compare(end) < 0; it.ForwardChar() {
		if it.HasTag(e.bulletTag) || it.Paintable() != nil || it.ChildAnchor() != nil || it.Char() == 0xFFFC {
			continue
		}
		if len(text) == 0 || it.TogglesTag(nil) {
			f, href := e.formatAt(it)
			if f != cur.Format || href != cur.Link {
				flush()
				cur = Run{Format: f, Link: href}
			}
		}
		text = append(text, rune(it.Char())) //nolint:gosec // a Unicode code point from GTK
	}
	flush()
	return line, size
}

// checkpoint keeps the state before a change as a step to go back to; a
// new change makes the steps undone so far unreachable.
func (e *Editor) checkpoint() {
	h := &e.hist
	h.undo = append(h.undo, e.state())
	h.redo = nil
	h.group = noGroup
	total := 0
	for _, s := range h.undo {
		total += s.size
	}
	drop := 0
	for len(h.undo)-drop > historySteps || total > historyText && len(h.undo)-drop > 1 {
		total -= h.undo[drop].size
		drop++
	}
	if drop > 0 {
		h.undo = append([]state(nil), h.undo[drop:]...)
	}
}

// beforeInsert records the state before text is inserted at offset at,
// unless the text continues the characters typed just before: typing
// continues a step within a word and with the spaces after it, and up to
// a pause of groupPause.
func (e *Editor) beforeInsert(at int, text string) {
	h := &e.hist
	runes := []rune(text)
	now := h.now()
	space := len(runes) == 1 && unicode.IsSpace(runes[0])
	continues := len(runes) == 1 && h.group == typingGroup && at == h.groupEnd &&
		now.Sub(h.groupAt) <= groupPause && (space || !h.groupSpace)
	if !continues && !h.inStep() {
		e.checkpoint()
	}
	if len(runes) == 1 {
		h.group, h.groupEnd, h.groupSpace, h.groupAt = typingGroup, at+1, space, now
	} else {
		h.group = noGroup
	}
}

// beforeDelete records the state before the text between start and end
// goes, unless the deletion continues single characters deleted just
// before (Backspace or Delete in a row, up to a pause of groupPause). A
// deleted selection is a step of its own; text typed in its place joins
// it, as typing over a selection replaces it.
func (e *Editor) beforeDelete(start, end *gtk.TextIter) {
	h := &e.hist
	from, to := start.Offset(), end.Offset()
	now := h.now()
	single := to-from == 1 && !e.hasImage(start, end)
	continues := single && h.group == deletingGroup && (to == h.groupEnd || from == h.groupEnd) &&
		now.Sub(h.groupAt) <= groupPause
	if !continues && !h.inStep() {
		e.checkpoint()
	}
	if single {
		h.group, h.groupEnd, h.groupAt = deletingGroup, from, now
		return
	}
	// The text typed in place of the selection belongs to this step.
	h.group, h.groupEnd, h.groupSpace, h.groupAt = typingGroup, from, false, now
}

// inStep reports whether a change belongs to the step its user action
// has recorded already; else it marks the action's step as recorded.
// GTK pastes formatted text piece by piece, and replaces a selection by
// deleting it first: either is one user action and one step.
func (h *history) inStep() bool {
	if h.actions == 0 {
		return false
	}
	if h.actionStep {
		return true
	}
	h.actionStep = true
	return false
}

// beginAction and endAction follow the buffer's user actions.
func (h *history) beginAction() { h.actions++ }

func (h *history) endAction() {
	if h.actions > 0 {
		h.actions--
	}
	if h.actions == 0 {
		h.actionStep = false
	}
}

// cursorMoved ends the current group when the cursor goes elsewhere than
// where the group's input continues.
func (e *Editor) cursorMoved(offset int) {
	if e.hist.group != noGroup && offset != e.hist.groupEnd {
		e.hist.group = noGroup
	}
}

// CanUndo and CanRedo report whether there is a step to undo or redo.
func (e *Editor) CanUndo() bool { return len(e.hist.undo) > 0 || e.cell != nil && e.cell.ed.CanUndo() }

// CanRedo reports whether there is an undone step to redo.
func (e *Editor) CanRedo() bool { return len(e.hist.redo) > 0 || e.cell != nil && e.cell.ed.CanRedo() }

// Undo takes back the last change; it reports false without one. In an open
// cell it goes back step by step; a cell the user has left is one step.
func (e *Editor) Undo() bool {
	if e.cell != nil {
		if e.cell.ed.Undo() {
			return true
		}
		e.settleCell()
	}
	h := &e.hist
	if len(h.undo) == 0 {
		return false
	}
	prev := h.undo[len(h.undo)-1]
	h.undo = h.undo[:len(h.undo)-1]
	h.redo = append(h.redo, e.stateFor(prev))
	e.restore(prev)
	return true
}

// Redo makes an undone change again; it reports false without one.
func (e *Editor) Redo() bool {
	if e.cell != nil && e.cell.ed.Redo() {
		return true
	}
	h := &e.hist
	if len(h.redo) == 0 {
		return false
	}
	next := h.redo[len(h.redo)-1]
	h.redo = h.redo[:len(h.redo)-1]
	h.undo = append(h.undo, e.stateFor(next))
	e.restore(next)
	return true
}

// stateFor is the state to come back to from other. A step in a table cell
// opens that cell both ways, wherever the user went since.
func (e *Editor) stateFor(other state) state {
	s := e.state()
	if other.cell != nil {
		s.cell = other.cell
	}
	return s
}

// restore puts s into the buffer in place of the text there.
func (e *Editor) restore(s state) {
	inCell := e.cellFocused()
	e.busy = true
	e.clear()
	e.load(s.lines)
	e.buffer.SelectRange(e.buffer.IterAtOffset(s.insert), e.buffer.IterAtOffset(s.bound))
	e.busy = false
	e.hist.group = noGroup
	e.syncButtons()
	if (s.cell == nil || !e.openCellAt(*s.cell)) && inCell {
		e.view.GrabFocus()
	}
	if e.cell == nil {
		e.view.ScrollMarkOnscreen(e.buffer.GetInsert())
	}
	e.notify()
}

// clear empties the buffer and forgets its images and placeholders. The
// link marks stay, one per address: text copied before keeps its links.
func (e *Editor) clear() {
	e.dropCell()
	e.tables = nil
	e.buffer.Delete(e.buffer.StartIter(), e.buffer.EndIter())
	e.images = map[uintptr]Line{}
	e.placeholders = nil
}
