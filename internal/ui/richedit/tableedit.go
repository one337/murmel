package richedit

import (
	"fmt"
	"slices"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/imagerefusal"
	"github.com/one337/murmel/internal/ui/richtext"
	"github.com/one337/murmel/internal/ui/weakref"
)

// A table in the text shows its cells as a message does. The cell being
// edited gets an editor of its own over what it shows, so that the table
// has the size it will have without it. Every change there goes into the
// table's HTML at once (Line.Raw): what the editor returns is always
// complete, and nothing has to be finished before saving or sending.

// Rows and columns of a new table; the first row is a header.
const (
	newTableRows    = 3
	newTableColumns = 3
)

// shownTable is a table in the text that can be edited.
type shownTable struct {
	anchor *gtk.TextChildAnchor
	box    *gtk.Box // the widget in the text
	view   *richtext.TableView
}

// cellPlace is the place of a cell: the line of its table in the text, its
// row and its column.
type cellPlace struct{ line, row, column int }

// cellEdit is the cell being edited.
type cellEdit struct {
	ed    *Editor // the field in the cell
	shown *shownTable
	table *table
	at    int // which of the table's cells
	// original is the content the field was loaded with, keeps tells that
	// it has formatting the editor does not know, which stays where the
	// text is not changed.
	original string
	keeps    bool
	// before is the table's HTML before the first change; stepped tells
	// that this is a step in the history, the steps-th.
	before  string
	stepped bool
	steps   int
	overlay *gtk.Overlay
}

// place is where the cell being edited is.
func (e *Editor) place() *cellPlace {
	c := e.cell
	if c == nil {
		return nil
	}
	cell := c.table.shape.Cells[c.at]
	return &cellPlace{e.buffer.IterAtChildAnchor(c.shown.anchor).Line(), cell.Row, cell.Column}
}

// root is the editor whose text holds the table that this one edits a cell
// of, else the editor itself.
func (e *Editor) root() *Editor {
	if o := e.outer.Value(); o != nil {
		return o
	}
	return e
}

// active is the editor the user writes in: the one in the open cell, else
// this one.
func (e *Editor) active() *Editor {
	if e.cell != nil {
		return e.cell.ed
	}
	return e
}

// Focus puts the focus into the text, or into the cell being edited.
func (e *Editor) Focus() bool { return e.active().view.GrabFocus() }

// InsertEmoji opens the emoji chooser at the cursor; it gives the focus
// back to the text when it closes.
func (e *Editor) InsertEmoji() { e.active().view.ActivateAction("misc.insert-emoji", nil) }

// cellFocused reports whether the focus is in the cell being edited.
func (e *Editor) cellFocused() bool {
	if e.cell == nil || e.view.Root() == nil {
		return false
	}
	focus := e.view.Root().Focus()
	return focus != nil && gtk.BaseWidget(focus).IsAncestor(e.cell.overlay)
}

// newTableButton is the button that inserts a table.
func (e *Editor) newTableButton() *gtk.Button {
	b := gtk.NewButtonFromIconName("murmel-table-symbolic")
	b.AddCSSClass("flat")
	b.SetTooltipText(i18n.Tr("Insert table (Ctrl+Shift+T)"))
	b.ConnectClicked(e.on(func(e *Editor) { e.InsertTable() }))
	return b
}

// InsertTable puts an empty table on its own line at the cursor and goes
// into its first cell. There is none inside a cell.
func (e *Editor) InsertTable() {
	if !e.formats() || e.cell != nil || e.outer.Value() != nil {
		return
	}
	e.checkpoint()
	e.busy = true
	e.buffer.DeleteSelection(true, true)
	it := e.buffer.IterAtMark(e.buffer.GetInsert())
	if line := it.Line(); e.isImageLine(line) {
		it.ForwardToLineEnd()
	} else if e.lineText(line) == "" {
		e.clearLine(line) // the empty line becomes the table's
		it, _ = e.buffer.IterAtLine(line)
	}
	if !it.StartsLine() {
		if !it.EndsLine() {
			it.ForwardToLineEnd()
		}
		e.buffer.Insert(it, "\n")
		line := it.Line()
		e.clearLine(line)
		it, _ = e.buffer.IterAtLine(line)
	}
	line := it.Line()
	e.insertImage(it, Line{Kind: FixedLine, Raw: newTable(newTableRows, newTableColumns)})
	if !it.EndsLine() || it.IsEnd() {
		e.buffer.Insert(it, "\n")
	}
	e.busy = false
	e.notify()
	e.openCellAt(cellPlace{line: line})
	e.cellHelp()
}

// addTable shows the table t, which is the line l, in the text at it.
func (e *Editor) addTable(it *gtk.TextIter, l Line, t *table) {
	box := newTableBox()
	view := richtext.ShowTable(t.shape, richtext.Options{MaxImageWidth: e.imagePx, MaxImageHeight: e.imagePx})
	box.Append(view.Widget)
	e.watchClicks(view.Grid)
	announceAs(box, t.shape.Size(), t.shape.Text())
	_, natural, _, _ := box.Measure(gtk.OrientationHorizontal, -1)
	anchor := e.insertWidget(it, l, stand{box, natural, -1})
	e.tables = slices.DeleteFunc(e.tables, func(s *shownTable) bool { return s.anchor.Deleted() })
	e.tables = append(e.tables, &shownTable{anchor: anchor, box: box, view: view})
}

// newTableBox holds a table in the text; its role can only be given when it
// is created.
func newTableBox() *gtk.Box {
	b := gtk.NewBuilderFromString(`<interface><object class="GtkBox" id="b">
<property name="accessible-role">group</property><property name="orientation">vertical</property></object></interface>`)
	return b.GetObject("b").Cast().(*gtk.Box)
}

// watchClicks opens the cell that is clicked.
func (e *Editor) watchClicks(grid *gtk.Grid) {
	ws, k := e.self, key(grid)
	click := gtk.NewGestureClick()
	click.SetPropagationPhase(gtk.PhaseCapture)
	ref := weakref.New(click)
	click.ConnectPressed(func(_ int, x, y float64) {
		e := ws.Value()
		if e == nil || !e.editable() {
			return
		}
		for _, s := range e.tables {
			if key(s.view.Grid) != k {
				continue
			}
			i := cellAtPoint(s.view, x, y)
			if i < 0 || e.isOpen(s, i) {
				return // the field takes it
			}
			ref.Do(func(g *gtk.GestureClick) { g.SetState(gtk.EventSequenceClaimed) })
			if e.openCell(s, i) {
				e.cursorToPoint(s.view.Grid, x, y)
			}
			return
		}
	})
	grid.AddController(click)
	grid.SetCursorFromName("text")
}

func (e *Editor) isOpen(s *shownTable, i int) bool {
	return e.cell != nil && e.cell.shown == s && e.cell.at == i
}

// cellAtPoint is the cell at a point of the table's grid, -1 for none.
func cellAtPoint(v *richtext.TableView, x, y float64) int {
	return slices.IndexFunc(v.Cells, func(content *gtk.Box) bool {
		r, ok := gtk.BaseWidget(cellBox(content)).ComputeBounds(v.Grid)
		return ok && x >= float64(r.X()) && x < float64(r.X()+r.Width()) && y >= float64(r.Y()) && y < float64(r.Y()+r.Height())
	})
}

// cellBox is the cell around content, whether it is being edited or not.
func cellBox(content *gtk.Box) gtk.Widgetter {
	w := content.Parent()
	if o, ok := w.(*gtk.Overlay); ok {
		return o.Parent()
	}
	return w
}

// cursorToPoint puts the cursor of the cell just opened where the click at
// x, y in from was, once the field has its size.
func (e *Editor) cursorToPoint(from gtk.Widgetter, x, y float64) {
	ed := e.cell.ed
	p := graphene.NewPointAlloc().Init(float32(x), float32(y))
	at, ok := gtk.BaseWidget(from).ComputePoint(e.cell.shown.box, p)
	if !ok {
		return
	}
	ws := e.self
	left := 20 // frames; a field that gets no size keeps the cursor at the end
	ed.view.AddTickCallback(func(w gtk.Widgetter, _ gdk.FrameClocker) bool {
		e := ws.Value()
		if e == nil || e.cell == nil || e.cell.ed != ed {
			return false
		}
		if ed.view.Width() == 0 {
			left--
			return left > 0
		}
		if in, ok := e.cell.shown.box.ComputePoint(ed.view, at); ok {
			bx, by := ed.view.WindowToBufferCoords(gtk.TextWindowWidget, int(in.X()), int(in.Y()))
			if it, ok := ed.view.IterAtLocation(bx, by); ok {
				ed.buffer.PlaceCursor(it)
				if e.menuInCell {
					e.syncMenu() // for what is there
				}
			}
		}
		return false
	})
}

// openCellAt opens the cell that takes the place p; it reports false if
// there is none.
func (e *Editor) openCellAt(p cellPlace) bool {
	start, _ := e.lineBounds(p.line)
	for _, s := range e.tables {
		if a := start.ChildAnchor(); a == nil || key(a) != key(s.anchor) {
			continue
		}
		t := readTable(e.images[key(s.anchor)].Raw)
		if t == nil {
			return false
		}
		if i := t.at(p.row, p.column); i >= 0 {
			return e.openCell(s, i)
		}
	}
	return false
}

// openCell puts an editor into cell i of the table s and the focus into it,
// the cursor behind the text.
func (e *Editor) openCell(s *shownTable, i int) bool {
	if !e.editable() {
		return false
	}
	e.closeCell()
	t := readTable(e.images[key(s.anchor)].Raw)
	if t == nil || i >= len(t.cells) {
		return false
	}
	ed := newEditor(e.imagePx, e.self)
	ed.hist.now = e.hist.now
	ed.plain = e.plain
	c := &cellEdit{ed: ed, shown: s, table: t, at: i, original: t.cell(i), before: t.html}
	c.keeps = len(Losses(c.original)) > 0
	if strings.Contains(c.original, "<") {
		ed.LoadHTML(c.original)
	} else {
		// Without elements line breaks are spaces here.
		ed.LoadHTML("<p>" + strings.Join(strings.Fields(c.original), " ") + "</p>")
	}
	cell := t.shape.Cells[i]
	ed.view.AddCSSClass("cell-view")
	switch cell.Align {
	case 0.5:
		ed.view.SetJustification(gtk.JustifyCenter)
	case 1:
		ed.view.SetJustification(gtk.JustifyRight)
	}
	// A text view asks for the height it had with its last width, and says
	// nothing when it needs less with the new one.
	height := gtk.NewAdjustment(0, 0, 0, 0, 0, 0)
	coreglib.BaseObject(height).NotifyProperty("upper", s.view.Refit())
	ed.view.SetVAdjustment(height)
	ed.view.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		[]coreglib.Value{*coreglib.NewValue(cellName(t.shape, i))})

	content := s.view.Cells[i]
	box := gtk.BaseWidget(cellBox(content)).Cast().(*gtk.Box)
	box.Remove(content)
	c.overlay = gtk.NewOverlay()
	c.overlay.SetVExpand(true)
	c.overlay.SetChild(content)
	c.overlay.AddOverlay(ed.view)
	c.overlay.SetMeasureOverlay(ed.view, true)
	c.overlay.AddOverlay(ed.Swatch())
	// Below the field it only gives the cell its size.
	content.SetChildVisible(false)
	box.Append(c.overlay)
	box.AddCSSClass("editing")

	e.cell = c
	ed.buffer.PlaceCursor(ed.buffer.EndIter())
	ed.OnChange(e.on((*Editor).cellChanged))
	e.tableBtn.SetSensitive(false)
	e.view.SetCursorVisible(false) // GTK shows it with the focus in the cell too
	s.view.SetCanFocus(true)
	ed.view.GrabFocus()
	ed.syncButtons()
	e.showCursorSoon()
	return true
}

// cellName is what screen readers say for a cell: the header of its column,
// if it has one, and its place.
func cellName(t *richtext.Table, i int) string {
	c := t.Cells[i]
	// TRANSLATORS: A cell of a table for screen readers.
	name := fmt.Sprintf(i18n.Tr("Row %[1]d, column %[2]d"), c.Row+1, c.Column+1)
	for _, h := range t.Cells {
		if text := h.Text(); h.Header && h.Row == 0 && c.Row > 0 && h.Column <= c.Column && c.Column < h.Column+h.ColumnSpan && text != "" {
			return text + ", " + name
		}
	}
	return name
}

// cellHelp has screen readers say how to get around in the table, when the
// user comes into it.
func (e *Editor) cellHelp() {
	if e.cell != nil {
		imagerefusal.Announce(e.cell.ed.view, i18n.Tr("Tab goes to the next cell, Escape leaves the table."))
	}
}

// content is the HTML of what the field in the cell shows.
func (c *cellEdit) content() string {
	switch {
	case !c.ed.Changed():
		return c.original
	case c.keeps || len(c.ed.Lines()) == 1 && strings.Contains(c.original, "<p"):
		return c.ed.HTML()
	}
	return cellHTML(c.ed.Lines())
}

// cellChanged takes a change in the open cell into the table.
func (e *Editor) cellChanged() {
	c := e.cell
	if c == nil {
		return
	}
	e.showCursorSoon()
	content := c.content()
	if content == c.table.cell(c.at) {
		return
	}
	t := readTable(c.table.setCell(c.at, content))
	if t == nil {
		return // the content is well-formed, so there is one
	}
	if !c.stepped {
		e.checkpoint()
		c.stepped, c.steps = true, len(e.hist.undo)
	}
	c.table = t
	e.setRaw(c.shown, t)
	c.shown.view.SetCell(c.at, t.shape.Cells[c.at])
	e.fitTable(c.shown)
	e.notify()
}

// setRaw makes t the table s shows, without showing it.
func (e *Editor) setRaw(s *shownTable, t *table) {
	k := key(s.anchor)
	l := e.images[k]
	l.Raw = t.html
	e.images[k] = l
	announceAs(s.box, t.shape.Size(), t.shape.Text())
}

// fitTable gives s the width it needs now, up to that of the text area.
func (e *Editor) fitTable(s *shownTable) {
	s.box.SetSizeRequest(-1, -1)
	_, natural, _, _ := s.box.Measure(gtk.OrientationHorizontal, -1)
	s.box.SetSizeRequest(e.fitting(natural), -1)
	for i, p := range e.placeholders {
		if box, ok := p.box.Get(); ok && key(box) == key(s.box) {
			e.placeholders[i].width = natural
		}
	}
}

// settleCell takes the step for the changes in the open cell out of the
// history when nothing is left of them.
func (e *Editor) settleCell() {
	c := e.cell
	if c.stepped && c.table.html == c.before && len(e.hist.undo) == c.steps {
		e.hist.undo = e.hist.undo[:c.steps-1]
	}
	c.stepped = false
	c.before = c.table.html
}

// closeCell takes the editor out of the open cell; its text stays.
func (e *Editor) closeCell() {
	c := e.cell
	if c == nil {
		return
	}
	e.settleCell()
	e.dropCell()
	content := c.shown.view.Cells[c.at]
	box := gtk.BaseWidget(c.overlay.Parent()).Cast().(*gtk.Box)
	c.overlay.SetChild(nil)
	box.Remove(c.overlay)
	content.SetChildVisible(true)
	box.Append(content)
	box.RemoveCSSClass("editing")
	c.shown.view.SetCanFocus(false)
}

// dropCell forgets the open cell, whose table goes.
func (e *Editor) dropCell() {
	if e.cell == nil {
		return
	}
	e.cell.ed.OnChange(nil)
	e.cell = nil
	e.tableBtn.SetSensitive(true)
	e.syncButtons()
}

// showCursor shows the text's cursor if the text has the focus, no cell is
// open and it can be edited. GTK draws a cursor made visible before that
// only if the focus comes from outside of the text, not from a cell.
func (e *Editor) showCursor() {
	if e.cell == nil && e.view.HasFocus() {
		e.view.SetCursorVisible(e.editable())
	}
}

// leaveTable goes out of the table with the open cell: before it, or to the
// line below it, which is made if there is none.
func (e *Editor) leaveTable(before bool) {
	c := e.cell
	if c == nil {
		return
	}
	it := e.buffer.IterAtChildAnchor(c.shown.anchor)
	if !before {
		it = e.lineBelow(it.Line())
	}
	e.saidFixed = key(c.shown.anchor) // the user comes from there
	e.buffer.PlaceCursor(it)
	e.view.GrabFocus()
	e.closeCell()
	e.view.ScrollMarkOnscreen(e.buffer.GetInsert())
}

// lineBelow is the start of the line after line, which is made if there is
// none.
func (e *Editor) lineBelow(line int) *gtk.TextIter {
	if line+1 == e.buffer.LineCount() {
		busy := e.busy
		e.busy = true
		e.buffer.Insert(e.buffer.EndIter(), "\n")
		e.busy = busy
	}
	it, _ := e.buffer.IterAtLine(line + 1)
	return it
}

// changeTable puts html in place of the table with the open cell, as one
// step, and opens the cell at row and column. "" takes the table away.
func (e *Editor) changeTable(html string, row, column int) {
	c := e.cell
	if c == nil {
		return
	}
	s := c.shown
	e.settleCell()
	e.checkpoint()
	if html == "" {
		e.leaveTable(false)
		e.busy = true
		start := e.buffer.IterAtChildAnchor(s.anchor)
		end := start.Copy()
		end.ForwardChars(2) // with the line end
		e.buffer.Delete(start, end)
		e.busy = false
		e.saidFixed = 0
		e.notify()
		return
	}
	e.closeCell()
	t := readTable(html)
	e.setRaw(s, t)
	s.box.Remove(s.view.Widget)
	s.view = richtext.ShowTable(t.shape, richtext.Options{MaxImageWidth: e.imagePx, MaxImageHeight: e.imagePx})
	e.watchClicks(s.view.Grid)
	s.box.Append(s.view.Widget)
	e.fitTable(s)
	e.openCell(s, max(0, t.at(row, column)))
	e.notify()
}

// tableAction is an entry of the context menu for the table around the open
// cell.
type tableAction struct {
	name string
	run  func(e *Editor, t *table, c richtext.Cell)
}

func tableActions() []tableAction {
	return []tableAction{
		{"row-above", func(e *Editor, t *table, c richtext.Cell) { e.addRow(t, c.Row, c.Column) }},
		{"row-below", func(e *Editor, t *table, c richtext.Cell) { e.addRow(t, c.Row+c.RowSpan, c.Column) }},
		{"column-before", func(e *Editor, t *table, c richtext.Cell) { e.addColumn(t, c.Row, c.Column) }},
		{"column-after", func(e *Editor, t *table, c richtext.Cell) { e.addColumn(t, c.Row, c.Column+c.ColumnSpan) }},
		{"delete-row", func(e *Editor, t *table, c richtext.Cell) {
			e.changeTable(t.deleteRow(c.Row), min(c.Row, t.shape.Rows-2), c.Column)
		}},
		{"delete-column", func(e *Editor, t *table, c richtext.Cell) {
			e.changeTable(t.deleteColumn(c.Column), c.Row, min(c.Column, t.shape.Columns-2))
		}},
		{"delete-table", func(e *Editor, _ *table, _ richtext.Cell) { e.changeTable("", 0, 0) }},
	}
}

// addRow puts an empty row before row at and goes there; it reports false
// if the table cannot get larger.
func (e *Editor) addRow(t *table, at, column int) bool {
	html, ok := t.insertRow(at)
	if !ok {
		return false
	}
	e.changeTable(html, at, column)
	return true
}

func (e *Editor) addColumn(t *table, row, at int) {
	if html, ok := t.insertColumn(at); ok {
		e.changeTable(html, row, at)
	}
}

// nextCell goes to the next or the previous cell; behind the last one it
// adds a row, before the first one it leaves the table.
func (e *Editor) nextCell(back bool) {
	c := e.cell
	switch {
	case back && c.at == 0:
		e.leaveTable(true)
	case back:
		e.openCell(c.shown, c.at-1)
	case c.at+1 < len(c.table.cells):
		e.openCell(c.shown, c.at+1)
	default:
		if !e.addRow(c.table, c.table.shape.Rows, 0) {
			e.leaveTable(false)
		}
	}
}

// cellBelow goes to the cell below; from the last row it goes nowhere, so
// that a second Enter does not send a message.
func (e *Editor) cellBelow() {
	c := e.cell
	cell := c.table.shape.Cells[c.at]
	if i := c.table.at(cell.Row+cell.RowSpan, cell.Column); i >= 0 {
		e.openCell(c.shown, i)
	}
}

// onCellKey handles the keys of the open cell that the text around it does
// not have. e is the editor with the table.
func (e *Editor) onCellKey(keyval uint, state gdk.ModifierType) bool {
	mods := state & gtk.AcceleratorGetDefaultModMask()
	switch keyval {
	case gdk.KEY_Tab, gdk.KEY_KP_Tab, gdk.KEY_ISO_Left_Tab:
		if mods&^gdk.ShiftMask != 0 {
			return false
		}
		e.nextCell(mods&gdk.ShiftMask != 0)
	case gdk.KEY_Return, gdk.KEY_KP_Enter, gdk.KEY_ISO_Enter:
		if mods&(gdk.ShiftMask|gdk.AltMask) != 0 {
			return false // a new line
		}
		e.cellBelow()
	case gdk.KEY_Escape:
		if mods != 0 {
			return false
		}
		e.leaveTable(false)
	default:
		return false
	}
	return true
}

// enterTable goes from the text into the table at the cursor: into its
// first cell, or back into its last one from behind it.
func (e *Editor) enterTable(back bool) bool {
	if e.buffer.HasSelection() {
		return false
	}
	it := e.buffer.IterAtMark(e.buffer.GetInsert())
	if back && it.StartsLine() {
		return false
	}
	it.SetLineOffset(0)
	a := it.ChildAnchor()
	if a == nil {
		return false
	}
	for _, s := range e.tables {
		if key(s.anchor) != key(a) {
			continue
		}
		i := 0
		if back {
			i = len(s.view.Cells) - 1
		}
		if e.openCell(s, i) {
			e.cellHelp()
			return true
		}
	}
	return false
}

// cellForMenu is the open cell's editor for a context menu at a point of
// the text, after opening the cell there; opened tells that it was closed
// before. nil: the point is in no cell.
func (e *Editor) cellForMenu(x, y int) (ed *Editor, opened bool) {
	p := graphene.NewPointAlloc().Init(float32(x), float32(y))
	for _, s := range e.tables {
		if s.anchor.Deleted() {
			continue
		}
		in, ok := e.view.ComputePoint(s.view.Grid, p)
		if !ok {
			continue
		}
		i := cellAtPoint(s.view, float64(in.X()), float64(in.Y()))
		if i < 0 {
			continue
		}
		if e.isOpen(s, i) {
			return e.cell.ed, false
		}
		if e.openCell(s, i) {
			return e.cell.ed, true
		}
	}
	return nil, false
}

// showCursorSoon keeps the cursor in the open cell in view until the table
// has its new size, which takes some frames: GTK only does so for the
// text's own cursor.
func (e *Editor) showCursorSoon() {
	if !e.view.Mapped() {
		return
	}
	running := e.scrolling > 0
	e.scrolling = 15
	if running {
		return
	}
	ws := e.self
	e.view.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		e := ws.Value()
		if e == nil {
			return false
		}
		e.showCellCursor()
		e.scrolling--
		return e.scrolling > 0
	})
}

// showCellCursor scrolls to the cursor in the open cell.
func (e *Editor) showCellCursor() {
	adj := e.view.VAdjustment()
	if e.cell == nil || adj == nil || e.cell.ed.view.Width() == 0 {
		return
	}
	view := e.cell.ed.view
	cursor, _ := view.CursorLocations(nil)
	x, y := view.BufferToWindowCoords(gtk.TextWindowWidget, cursor.X(), cursor.Y())
	p, ok := view.ComputePoint(e.view, graphene.NewPointAlloc().Init(float32(x), float32(y)))
	if !ok {
		return
	}
	const space = 6 // the cell's edge
	top, bottom := float64(p.Y())-space, float64(p.Y())+float64(cursor.Height())+space
	switch height := float64(e.view.Height()); {
	case top < 0:
		adj.SetValue(adj.Value() + top)
	case bottom > height:
		adj.SetValue(adj.Value() + min(bottom-height, top))
	}
}
