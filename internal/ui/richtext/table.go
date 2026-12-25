package richtext

import (
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/weakref"
)

// Bounds for tables from other users. A larger table is shown as text, one
// paragraph for each cell.
const (
	MaxTableColumns = 50
	MaxTableCells   = 1000 // of one message
)

// Table is a table with its cells in reading order.
type Table struct {
	Rows, Columns int
	Cells         []Cell

	html string // what Parse read it from
}

// Cell is a cell of a table: its place, how many rows and columns it takes
// and what is in it. A table inside a cell is text.
type Cell struct {
	Row, Column         int
	RowSpan, ColumnSpan int
	Header              bool
	// Align is where the text stands in the cell: 0 left, 0.5 centred, 1
	// right.
	Align  float32
	Blocks []Block
}

// eachBlock calls f for the blocks and those in the cells of tables, in
// reading order.
func eachBlock(blocks []Block, f func(Block)) {
	for _, b := range blocks {
		f(b)
		if b.Table != nil {
			for _, c := range b.Table.Cells {
				eachBlock(c.Blocks, f)
			}
		}
	}
}

// HasImages reports whether there is an image in blocks.
func HasImages(blocks []Block) bool {
	found := false
	eachBlock(blocks, func(b Block) { found = found || b.Image != nil })
	return found
}

// ReadTable reads the table that html starts with, also one without any
// text. nil: there is none, or it is too large.
func ReadTable(html string) *Table {
	d := decoder(html)
	tok, _ := d.Token()
	if start, ok := tok.(xml.StartElement); !ok || !strings.EqualFold(start.Name.Local, "table") {
		return nil
	}
	p := &parser{bol: true, rules: new(int), items: new(int)}
	p.openLook(tok.(xml.StartElement))
	t := p.readTable(d)
	if len(t.Cells) == 0 || len(t.Cells) > MaxTableCells || !t.place() {
		return nil
	}
	return t
}

// readTable reads a table up to its end. What stands in it outside of a cell
// goes to p, before the table, as in browsers.
func (p *parser) readTable(d *xml.Decoder) *Table {
	t := &Table{}
	row := p.look()  // that of the open row
	var cell *parser // the open cell
	closeCell := func() {
		if cell != nil {
			cell.flush()
			t.Cells[len(t.Cells)-1].Blocks = cell.blocks
			cell = nil
		}
	}
	for depth := 1; depth > 0; {
		tok, err := d.Token()
		if tok == nil || err != nil {
			break
		}
		to := p
		if cell != nil {
			to = cell
		}
		switch tok := tok.(type) {
		case xml.CharData:
			if to.skip == 0 && (cell != nil || strings.TrimSpace(string(tok)) != "") {
				to.text(string(tok))
			}
		case xml.StartElement:
			name := strings.ToLower(tok.Name.Local)
			switch {
			case to.skip > 0:
				to.start(tok)
			case name == "table":
				depth++
				to.start(tok)
			case depth > 1:
				to.start(tok)
			case name == "tr":
				closeCell()
				row = p.look().In(tok)
				t.Rows++
			case name == "td" || name == "th":
				closeCell()
				t.Rows = max(t.Rows, 1)
				t.Cells = append(t.Cells, newCell(tok, t.Rows-1))
				cell = &parser{bol: true, rules: p.rules, items: p.items, base: row.In(tok)}
			case name != "thead" && name != "tbody" && name != "tfoot" && name != "colgroup" && name != "col":
				to.start(tok)
			}
		case xml.EndElement:
			name := strings.ToLower(tok.Name.Local)
			switch {
			case to.skip > 0:
				to.end(name)
			case name == "table":
				if depth--; depth > 0 {
					to.end(name)
				}
			case depth == 1 && (name == "td" || name == "th" || name == "tr"):
				closeCell()
			default:
				to.end(name)
			}
		}
	}
	closeCell()
	return t
}

func newCell(t xml.StartElement, row int) Cell {
	c := Cell{Row: row, RowSpan: spanOf(t, "rowspan"), ColumnSpan: spanOf(t, "colspan"), Header: strings.EqualFold(t.Name.Local, "th")}
	align := strings.ToLower(attr(t, "align"))
	for _, rule := range strings.Split(strings.ToLower(attr(t, "style")), ";") {
		if k, v, ok := strings.Cut(rule, ":"); ok && strings.TrimSpace(k) == "text-align" {
			align = strings.TrimSpace(v)
		}
	}
	switch {
	case align == "center" || align == "" && c.Header:
		c.Align = 0.5
	case align == "right":
		c.Align = 1
	}
	return c
}

// spanOf is how many rows or columns a cell takes, 1 if it does not say.
func spanOf(t xml.StartElement, name string) int {
	n, err := strconv.Atoi(strings.TrimSpace(attr(t, name)))
	if err != nil || n < 1 {
		return 1
	}
	return min(n, MaxTableCells)
}

// addTable adds t with every cell in its place. A table that is too large
// or has only one cell (some clients make frames that way) becomes the
// paragraphs of its cells, one without any text nothing.
func (p *parser) addTable(t *Table) {
	var content []Block
	for _, c := range t.Cells {
		content = append(content, c.Blocks...)
	}
	if len(content) == 0 {
		return
	}
	p.cells += len(t.Cells)
	if len(t.Cells) == 1 || p.cells > MaxTableCells || !t.place() {
		p.add(content...)
		return
	}
	p.add(Block{Table: t})
}

// place gives the cells their columns: each takes the first free place in
// its row, cells that reach down from the rows above keep theirs. false:
// the table has too many columns.
func (t *Table) place() bool {
	var until [MaxTableColumns]int // the row from which on a column is free
	row, column := 0, 0
	for i := range t.Cells {
		c := &t.Cells[i]
		if c.Row != row {
			row, column = c.Row, 0
		}
		c.RowSpan = min(c.RowSpan, t.Rows-c.Row)
		for column < MaxTableColumns && until[column] > row {
			column++
		}
		if column == MaxTableColumns {
			return false
		}
		c.Column = column
		// A cell ends where one from above is in the way.
		span := 0
		for span < c.ColumnSpan && column < MaxTableColumns && until[column] <= row {
			until[column] = row + c.RowSpan
			column++
			span++
		}
		if span < c.ColumnSpan && column == MaxTableColumns {
			return false
		}
		c.ColumnSpan = span
		t.Columns = max(t.Columns, column)
	}
	return true
}

// Size names the size of t.
func (t *Table) Size() string {
	// TRANSLATORS: A table for screen readers: %[1]s is "3 rows", %[2]s
	// "2 columns".
	return fmt.Sprintf(i18n.Tr("Table with %[1]s and %[2]s"),
		fmt.Sprintf(i18n.TrN("%d row", "%d rows", t.Rows), t.Rows),
		fmt.Sprintf(i18n.TrN("%d column", "%d columns", t.Columns), t.Columns))
}

const (
	// A column gets no narrower than its longest word, up to wordChars
	// characters; longer words break.
	wordChars = 14
	// In a table that scrolls sideways words break only when they are
	// longer than wholeWordChars characters.
	wholeWordChars = 30
)

// table builds a table. One that cannot get narrow enough scrolls
// sideways, and then its words need not break.
func (b *builder) table(t *Table) gtk.Widgetter {
	return b.tableView(t).Widget
}

func (b *builder) tableView(t *Table) *TableView {
	grid, first := newTableGrid(), len(b.selectable)
	if !b.still {
		grid.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(t.Size())})
	}
	v := &TableView{Grid: grid, opt: b.opt, size: &tableSize{}}
	for _, c := range t.Cells {
		box := gtk.NewBox(gtk.OrientationVertical, 4)
		addCellClasses(&box.Widget, c)
		content := box
		if b.still {
			content = gtk.NewBox(gtk.OrientationVertical, 4)
			box.Append(content)
		}
		b.cell(content, c)
		grid.Attach(box, c.Column, c.Row, c.ColumnSpan, c.RowSpan)
		v.Cells = append(v.Cells, content)
	}
	wrapCells(grid, false)
	v.size.narrowest, _, _, _ = grid.Measure(gtk.OrientationHorizontal, -1)
	scroll := gtk.NewScrolledWindow()
	scroll.SetCanFocus(!b.still)
	// External: the height is the one set below.
	scroll.SetPolicy(gtk.PolicyAutomatic, gtk.PolicyExternal)
	scroll.SetPropagateNaturalWidth(true)
	scroll.SetHAlign(gtk.AlignStart)
	view := NewViewport()
	view.SetChild(grid)
	scroll.SetChild(view)
	v.Widget = scroll
	if b.opt.CopyTable != nil {
		b.copyable(scroll, b.selectable[first:], t)
	}
	// GTK would give a table the height it needs when it is as narrow as can
	// be. It gets the one for the width there is.
	ref, size := weakref.New(scroll), v.size
	fit := func() {
		ref.Do(func(scroll *gtk.ScrolledWindow) {
			view, _ := scroll.Child().(*gtk.Viewport)
			if view == nil || view.Child() == nil {
				return
			}
			grid := view.Child().(*gtk.Grid)
			if scrolls := view.Width() > 0 && size.narrowest > view.Width(); scrolls != size.whole {
				size.whole = scrolls
				wrapCells(grid, scrolls)
			}
			least, width, _, _ := grid.Measure(gtk.OrientationHorizontal, -1)
			if view.Width() > 0 {
				width = max(least, min(width, view.Width()))
			}
			if _, height, _, _ := grid.Measure(gtk.OrientationVertical, width); height != scroll.MinContentHeight() {
				scroll.SetMinContentHeight(height)
			}
		})
	}
	fit()
	// Not while GTK is giving out the space.
	v.later = func() { glib.IdleAdd(fit) }
	coreglib.BaseObject(scroll.HAdjustment()).NotifyProperty("page-size", v.later)
	coreglib.BaseObject(scroll.VAdjustment()).NotifyProperty("upper", v.later)
	return v
}

// cell appends what is in c to box.
func (b *builder) cell(box *gtk.Box, c Cell) {
	n := len(b.paragraphs)
	b.inCell = true
	b.add(box, c.Blocks)
	b.inCell = false
	if b.still && len(c.Blocks) == 0 {
		box.Append(gtk.NewLabel("")) // as high as one with text
	}
	for _, l := range b.paragraphs[n:] {
		l.SetXAlign(c.Align)
		switch c.Align {
		case 0.5:
			l.SetJustify(gtk.JustifyCenter)
		case 1:
			l.SetJustify(gtk.JustifyRight)
		}
		l.SetMaxWidthChars(-1)
	}
	if b.still {
		box.SetSizeRequest(stillCellWidth, -1)
		// A text view keeps a pixel for the cursor: without it the field in
		// the cell would wrap a text that just fits here.
		box.SetMarginEnd(1)
		box.SetCanTarget(false)
		box.SetCanFocus(false)
	}
}

// stillCellWidth is how wide a cell is at least in the editor (px), so that
// an empty one can be seen and clicked.
const stillCellWidth = 48

// tableSize is what a table's layout remembers.
type tableSize struct {
	narrowest int  // the width below which it scrolls sideways
	whole     bool // it does: see wrapCells
}

// TableView shows a table for the editor.
type TableView struct {
	Widget *gtk.ScrolledWindow
	Grid   *gtk.Grid
	// Cells hold what the cells show, in the order of Table.Cells; each is
	// the only child of its cell in Grid.
	Cells []*gtk.Box

	opt   Options
	size  *tableSize
	later func() // gives the table its height
}

// ShowTable is t as Build shows it, for the editor: it can be scrolled
// sideways, but nothing in it can be clicked or focused, and it has no name
// for screen readers. Empty cells are as high as a line.
func ShowTable(t *Table, opt Options) *TableView {
	b := &builder{opt: opt, still: true}
	return b.tableView(t)
}

// SetCanFocus lets the focus into the table, for a field in one of its
// cells.
func (v *TableView) SetCanFocus(on bool) { v.Widget.SetCanFocus(on) }

// Refit returns what gives the table the height it needs after something
// put into its cells got another one. It does not hold the table.
func (v *TableView) Refit() func() {
	grid, later := weakref.New(v.Grid), v.later
	return func() {
		glib.IdleAdd(func() { grid.Do(func(g *gtk.Grid) { g.QueueResize() }) })
		later()
	}
}

// SetCell shows c, which has changed, in place of cell i.
func (v *TableView) SetCell(i int, c Cell) {
	box := v.Cells[i]
	for w := box.FirstChild(); w != nil; w = box.FirstChild() {
		box.Remove(w)
	}
	b := &builder{opt: v.opt, still: true}
	b.cell(box, c)
	wrapCells(v.Grid, false)
	v.size.narrowest, _, _, _ = v.Grid.Measure(gtk.OrientationHorizontal, -1)
	if v.size.whole {
		wrapCells(v.Grid, true)
	}
	v.later()
}

// Text is what the cell shows, on one line.
func (c Cell) Text() string {
	var words []string
	for _, b := range c.Blocks {
		if b.Marker != "" {
			words = append(words, b.Marker)
		}
		if b.Image != nil {
			words = append(words, i18n.Tr("Image"))
			continue
		}
		words = append(words, strings.Fields(PlainText(b.Markup))...)
	}
	return strings.Join(words, " ")
}

// Text is the text of the cells, row by row.
func (t *Table) Text() string {
	var b strings.Builder
	row := 0
	for i, c := range t.Cells {
		switch {
		case i == 0:
		case c.Row != row:
			b.WriteString("; ")
		default:
			b.WriteString(", ")
		}
		row = c.Row
		b.WriteString(c.Text())
	}
	return b.String()
}

// wrapCells sets where the text in the cells of grid wraps: between words,
// and inside those longer than a column has to be. whole keeps all but very
// long words in one piece.
func wrapCells(grid *gtk.Grid, whole bool) {
	eachText(grid, func(l *gtk.Label) {
		word := longest(strings.Fields(l.Text()))
		mode, chars := pango.WrapWordChar, min(wordChars, word)
		switch {
		case whole && word <= wholeWordChars:
			mode, chars = pango.WrapWord, -1
		case whole:
			chars = wholeWordChars
		}
		l.SetWrapMode(mode)
		l.SetWidthChars(chars)
	})
}

// eachText calls f for the paragraphs in the cells in w, also in one that
// the editor has put its field over.
func eachText(w gtk.Widgetter, f func(*gtk.Label)) {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		switch c := c.(type) {
		case *gtk.Label:
			if c.Wrap() {
				f(c)
			}
		case *gtk.Box, *gtk.Overlay:
			eachText(c, f)
		}
	}
}

func addCellClasses(w *gtk.Widget, c Cell) {
	w.AddCSSClass("rich-cell")
	// Every line between cells is drawn once.
	if c.Row == 0 {
		w.AddCSSClass("top")
	}
	if c.Column == 0 {
		w.AddCSSClass("start")
	}
	if c.Header {
		w.AddCSSClass("header")
	}
}

// longest is the length of the longest of texts in characters.
func longest(texts []string) int {
	n := 0
	for _, s := range texts {
		n = max(n, len([]rune(s)))
	}
	return n
}

// newTableGrid is a grid screen readers know as a group with a name; the
// role can only be set when it is made.
func newTableGrid() *gtk.Grid {
	b := gtk.NewBuilderFromString(`<interface><object class="GtkGrid" id="grid">
<property name="accessible-role">group</property></object></interface>`)
	return b.GetObject("grid").Cast().(*gtk.Grid)
}
