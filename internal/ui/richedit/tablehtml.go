package richedit

import (
	"encoding/xml"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/one337/murmel/internal/ui/richtext"
)

// newTableStart begins a table made in Murmel. Clients built on Qt draw no
// lines between the cells without these attributes.
const newTableStart = `<table border="1" cellspacing="0" cellpadding="4">`

// newTable is the HTML of an empty table whose first row is a header.
func newTable(rows, columns int) string {
	var b strings.Builder
	b.WriteString(newTableStart)
	for r := range rows {
		cell := "<td></td>"
		if r == 0 {
			cell = "<th></th>"
		}
		b.WriteString("<tr>" + strings.Repeat(cell, columns) + "</tr>")
	}
	return b.String() + "</table>"
}

// table is the HTML of a table with the places of its rows and cells. A
// change writes only what it is about; everything else stays byte for byte.
type table struct {
	html  string
	shape *richtext.Table // the cells in reading order, with their places
	rows  []span          // with their tags
	inner []span          // of the rows, between their tags
	cells []cellAt        // as in shape
}

// cellAt is where a cell is in the HTML.
type cellAt struct {
	span
	inner span // between its tags
}

// readTable reads the well-formed HTML of one table. nil: there is no
// table, or one with a cell outside of a row, which cannot be changed.
func readTable(s string) *table {
	t := scanTable(s)
	if t == nil {
		return nil
	}
	// Elements without an end tag get one, and cells the size they have:
	// one said to be larger than its place would grow with a change.
	var edits []edit
	for i, r := range t.rows {
		if t.inner[i].from == r.to {
			edits = append(edits, edit{span{r.to - len("/>"), r.to}, "></tr>"})
		}
	}
	for i, c := range t.cells {
		tok, _ := xml.NewDecoder(strings.NewReader(s[c.from:c.inner.from])).RawToken()
		start, _ := tok.(xml.StartElement)
		for _, size := range []struct {
			attr string
			n    int
		}{{"rowspan", t.shape.Cells[i].RowSpan}, {"colspan", t.shape.Cells[i].ColumnSpan}} {
			if said := attrOf(start, size.attr); said != "" && said != strconv.Itoa(size.n) {
				edits = append(edits, t.spanned(i, size.attr, size.n))
			}
		}
		if c.inner.from == c.to {
			edits = append(edits, edit{span{c.to - len("/>"), c.to}, "></" + start.Name.Local + ">"})
		}
	}
	if len(edits) == 0 {
		return t
	}
	return scanTable(t.with(edits))
}

func scanTable(s string) *table {
	t := &table{html: s, shape: richtext.ReadTable(s)}
	if t.shape == nil {
		return nil
	}
	d := xml.NewDecoder(strings.NewReader(s))
	d.CharsetReader = richtext.SameCharset
	var open []string
	row, cell := -1, -1 // how many elements are around the open one
	for {
		at := span{from: int(d.InputOffset())}
		tok, err := d.Token()
		if tok == nil || err != nil {
			break
		}
		at.to = int(d.InputOffset())
		switch tok := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(tok.Name.Local)
			switch depth := len(open); {
			case cell >= 0:
			case name == "tr" && row < 0 && depth > 0 && tableParts[open[depth-1]] && !slices.Contains(open[1:], "table"):
				t.rows, t.inner = append(t.rows, at), append(t.inner, span{at.to, at.to})
				row = depth
			case (name == "td" || name == "th") && row >= 0 && depth == row+1:
				t.cells = append(t.cells, cellAt{at, span{at.to, at.to}})
				cell = depth
			}
			open = append(open, name)
		case xml.EndElement:
			open = open[:len(open)-1]
			switch len(open) {
			case cell:
				c := &t.cells[len(t.cells)-1]
				c.inner.to, c.to = at.from, at.to
				cell = -1
			case row:
				i := len(t.rows) - 1
				t.inner[i].to, t.rows[i].to = at.from, at.to
				row = -1
			}
		}
	}
	if len(t.cells) != len(t.shape.Cells) || len(t.rows) != t.shape.Rows {
		return nil
	}
	return t
}

// tableParts are the elements rows stand in.
var tableParts = map[string]bool{"table": true, "thead": true, "tbody": true, "tfoot": true}

// edit is a part of the HTML and what takes its place.
type edit struct {
	span
	text string
}

// with is the HTML after edits, which do not overlap. Those at the same
// place come in their order.
func (t *table) with(edits []edit) string {
	slices.SortStableFunc(edits, func(a, b edit) int {
		if a.from != b.from {
			return a.from - b.from
		}
		return a.to - b.to
	})
	var b strings.Builder
	at := 0
	for _, e := range edits {
		b.WriteString(t.html[at:e.from])
		b.WriteString(e.text)
		at = e.to
	}
	return b.String() + t.html[at:]
}

// cell is the HTML in cell i.
func (t *table) cell(i int) string { return t.html[t.cells[i].inner.from:t.cells[i].inner.to] }

// setCell is the HTML with content in cell i.
func (t *table) setCell(i int, content string) string {
	return t.with([]edit{{t.cells[i].inner, content}})
}

// at is the cell at a place, -1 if there is none.
func (t *table) at(row, column int) int {
	return slices.IndexFunc(t.shape.Cells, func(c richtext.Cell) bool {
		return c.Row <= row && row < c.Row+c.RowSpan && c.Column <= column && column < c.Column+c.ColumnSpan
	})
}

// allHeaders reports whether row has only header cells.
func (t *table) allHeaders(row int) bool {
	any := false
	for column := range t.shape.Columns {
		if i := t.at(row, column); i >= 0 {
			if !t.shape.Cells[i].Header {
				return false
			}
			any = true
		}
	}
	return any
}

// insertRow is the HTML with an empty row before row at (Rows: at the end).
// Its cells stand like those of the row next to it; a cell that reaches
// over the place gets a row longer. false: the table would be too large.
func (t *table) insertRow(at int) (string, bool) {
	if len(t.cells)+t.shape.Columns > richtext.MaxTableCells {
		return "", false
	}
	like := max(at-1, 0)
	headers := t.allHeaders(like)
	var edits []edit
	var row strings.Builder
	row.WriteString("<tr>")
	for column := 0; column < t.shape.Columns; column++ {
		if i := t.at(at, column); i >= 0 && t.shape.Cells[i].Row < at {
			c := t.shape.Cells[i]
			edits = append(edits, t.spanned(i, "rowspan", c.RowSpan+1))
			column += c.ColumnSpan - 1
			continue
		}
		name, align := "td", ""
		if i := t.at(like, column); i >= 0 {
			c := t.shape.Cells[i]
			if c.Header && !headers {
				name = "th"
			}
			align = alignOf(c, name == "th")
		}
		row.WriteString("<" + name + align + "></" + name + ">")
	}
	row.WriteString("</tr>")
	place := t.rows[len(t.rows)-1].to
	if at < len(t.rows) {
		place = t.rows[at].from
	}
	return t.with(append(edits, edit{span{place, place}, row.String()})), true
}

// alignOf is the attribute that aligns a new cell like c.
func alignOf(c richtext.Cell, header bool) string {
	switch {
	case c.Align == 1:
		return ` align="right"`
	case c.Align == 0.5 && !c.Header:
		return ` align="center"`
	case c.Align == 0 && header:
		return ` align="left"`
	}
	return ""
}

// insertColumn is the HTML with an empty column before column at (Columns:
// at the end). A cell that reaches over the place gets a column wider; a
// row that ends before it stays as it is. false: the table would be too
// large.
func (t *table) insertColumn(at int) (string, bool) {
	if t.shape.Columns >= richtext.MaxTableColumns || len(t.cells)+t.shape.Rows > richtext.MaxTableCells {
		return "", false
	}
	var edits []edit
	for row := range t.rows {
		if i := t.at(row, at); i >= 0 && t.shape.Cells[i].Column < at {
			if c := t.shape.Cells[i]; c.Row == row {
				edits = append(edits, t.spanned(i, "colspan", c.ColumnSpan+1))
			}
			continue
		}
		if t.gap(row, at) < at {
			continue // a cell put in would get into the gap
		}
		name := "td"
		if t.allHeaders(row) {
			name = "th"
		}
		edits = append(edits, t.insertCell(row, at, "<"+name+"></"+name+">"))
	}
	return t.with(edits), true
}

// gap is the first column before column end that has no cell in row, end if
// all have one.
func (t *table) gap(row, end int) int {
	for column := range end {
		if t.at(row, column) < 0 {
			return column
		}
	}
	return end
}

// insertCell puts the HTML of a cell into row, before the first cell that
// starts at column or later.
func (t *table) insertCell(row, column int, cell string) edit {
	place := t.inner[row].to
	for i, c := range t.shape.Cells {
		if c.Row == row && c.Column >= column {
			place = t.cells[i].from
			break
		}
		if c.Row == row {
			place = t.cells[i].to
		}
	}
	return edit{span{place, place}, cell}
}

// without is the HTML after edits that take cells away, "" if none is left.
func (t *table) without(edits []edit) string {
	if s := t.with(edits); richtext.ReadTable(s) != nil {
		return s
	}
	return ""
}

// deleteRow is the HTML without row, "" if no cell is left. A cell that
// reaches into it gets a row shorter; one that starts in it and goes on
// moves to the next row.
func (t *table) deleteRow(row int) string {
	edits := []edit{{t.rows[row], ""}}
	next := 0 // the first column of the next row not looked at for gaps
	for i, c := range t.shape.Cells {
		if c.RowSpan == 1 || row < c.Row || row >= c.Row+c.RowSpan {
			continue
		}
		shorter := t.spanned(i, "rowspan", c.RowSpan-1)
		if c.Row < row {
			edits = append(edits, shorter)
			continue
		}
		moved := t.html[t.cells[i].from:shorter.from] + shorter.text + t.html[shorter.to:t.cells[i].to]
		// Without a cell in each place before it, it would move over.
		for ; next < c.Column; next++ {
			if t.at(row+1, next) < 0 {
				edits = append(edits, t.insertCell(row+1, next, "<td></td>"))
			}
		}
		edits = append(edits, t.insertCell(row+1, c.Column, moved))
	}
	return t.without(edits)
}

// deleteColumn is the HTML without column, "" if no cell is left. A
// cell that takes more columns gets one narrower.
func (t *table) deleteColumn(column int) string {
	var edits []edit
	for i, c := range t.shape.Cells {
		switch {
		case column < c.Column || column >= c.Column+c.ColumnSpan:
		case c.ColumnSpan > 1:
			edits = append(edits, t.spanned(i, "colspan", c.ColumnSpan-1))
		default:
			edits = append(edits, edit{t.cells[i].span, ""})
		}
	}
	return t.without(edits)
}

var spanAttrs = map[string]*regexp.Regexp{
	"rowspan": regexp.MustCompile(`(?i)^\s*rowspan\s*=\s*("[^"]*"|'[^']*')`),
	"colspan": regexp.MustCompile(`(?i)^\s*colspan\s*=\s*("[^"]*"|'[^']*')`),
}

// spanned changes how many rows or columns cell i takes, in its start tag.
func (t *table) spanned(i int, attr string, n int) edit {
	c := t.cells[i]
	at := span{c.from, c.inner.from}
	if strings.HasSuffix(t.html[at.from:at.to], "/>") {
		at.to -= len("/>")
	} else {
		at.to -= len(">")
	}
	value := " " + attr + `="` + strconv.Itoa(n) + `"`
	// Outside of the values of other attributes.
	tag := t.html[at.from:at.to]
	for _, m := range tagAttr.FindAllStringIndex(tag, -1) {
		if spanAttrs[attr].MatchString(tag[m[0]:m[1]]) {
			return edit{span{at.from + m[0], at.from + m[1]}, value}
		}
	}
	if n == 1 {
		value = ""
	}
	return edit{span{at.to, at.to}, value}
}

var tagAttr = regexp.MustCompile(`\s*[^\s="'<>/]+\s*=\s*("[^"]*"|'[^']*')`)

// cellHTML writes lines as the content of a cell: paragraphs without
// elements of their own, so that a cell with one line is only its text.
func cellHTML(lines []Line) string {
	if slices.ContainsFunc(lines, func(l Line) bool { return l.Kind != ParaLine }) {
		return HTML(lines)
	}
	var b strings.Builder
	for i, l := range lines {
		if i > 0 {
			b.WriteString("<br/>")
		}
		b.WriteString(runsHTML(l.Runs))
	}
	return b.String()
}
