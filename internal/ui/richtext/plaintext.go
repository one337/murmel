package richtext

import (
	"encoding/xml"
	"slices"
	"strings"
)

// blockElements start a new line in PlainText, like a paragraph does.
var blockElements = map[string]bool{
	"address": true, "article": true, "aside": true, "audio": true,
	"blockquote": true, "canvas": true, "dd": true, "div": true, "dl": true,
	"fieldset": true, "figcaption": true, "figure": true, "footer": true,
	"form": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true,
	"h6": true, "header": true, "hgroup": true, "hr": true, "li": true, "noscript": true,
	"ol": true, "output": true, "p": true, "pre": true, "section": true,
	"table": true, "tfoot": true, "ul": true, "video": true,
}

// How plainText parts the cells and the rows of a table: characters that
// are in no text, as Tidy drops them.
const (
	cellEnd = "\x1f"
	rowEnd  = "\x1e"
)

// PlainText returns the text of message HTML or of Pango markup: tags are
// dropped, entities decoded, and <br> and the start and end of a block
// element start a new line. A <br> after text right before a block or its
// end leaves an empty line, as Parse shows it. A row of a table is a line
// with a tab between its cells, as spreadsheets take it.
func PlainText(markup string) string {
	return strings.NewReplacer(cellEnd, "\t", rowEnd, "\n").Replace(plainText(markup))
}

// Preview returns the text of message HTML on one line. Only the rows of a
// table are lines of their own, with a bar between their cells.
func Preview(markup string) string {
	var lines []string
	for row := range strings.SplitSeq(plainText(markup), rowEnd) {
		cells := strings.Split(row, cellEnd)
		for i, c := range cells {
			cells[i] = strings.Join(strings.Fields(c), " ")
		}
		if slices.ContainsFunc(cells, func(c string) bool { return c != "" }) {
			lines = append(lines, strings.Join(cells, " | "))
		}
	}
	return strings.Join(lines, "\n")
}

func plainText(markup string) string {
	if markup == "" {
		return ""
	}
	// A table with only one cell is a frame around text (see addTable), so
	// the cells are counted first.
	var tokens []xml.Token
	var open []int // the tables around, as places in tokens
	cells := map[int]int{}
	d := decoder(markup)
	for {
		tok, err := d.Token()
		if err != nil {
			break
		}
		switch name, start := tag(tok); {
		case name == "table" && start:
			open = append(open, len(tokens))
		case name == "table" && len(open) > 0:
			open = open[:len(open)-1]
		case (name == "td" || name == "th") && start && len(open) > 0:
			cells[open[len(open)-1]]++
		}
		tokens = append(tokens, xml.CopyToken(tok))
	}
	w := plainWriter{}
	for i, tok := range tokens {
		switch name, start := tag(tok); {
		case w.tables > 0:
			w.inTable(tok)
		case name == "table" && start && cells[i] > 1:
			w.block(rowEnd)
			w.tables = 1
		default:
			w.token(tok)
		}
	}
	return w.b.String()
}

// tag is the name of the element whose start or end tok is, in lower case;
// "" for text.
func tag(tok xml.Token) (name string, start bool) {
	switch t := tok.(type) {
	case xml.StartElement:
		return strings.ToLower(t.Name.Local), true
	case xml.EndElement:
		return strings.ToLower(t.Name.Local), false
	}
	return "", false
}

type plainWriter struct {
	b            strings.Builder
	atBreak      bool
	text, broken bool // text on this line; a <br> after text since the last block
	// tables is how many tables are open, one with rows and those in its
	// cells: the text of a cell is on one line.
	tables int
	cell   *strings.Builder // the open cell
	cells  int              // how many the row has so far
	row    bool             // the line has something of the table
}

// block starts a new line, with sep, at the start or end of a block.
func (w *plainWriter) block(sep string) {
	if !w.atBreak || w.broken {
		w.b.WriteString(sep)
	}
	w.atBreak, w.text, w.broken = true, false, false
}

func (w *plainWriter) token(tok xml.Token) {
	if t, ok := tok.(xml.CharData); ok {
		if len(t) > 0 {
			w.b.Write(t)
			w.atBreak, w.text = false, true
		}
		return
	}
	switch name, start := tag(tok); {
	case name == "br" && start:
		w.b.WriteByte('\n')
		w.atBreak, w.text, w.broken = true, false, w.text || w.broken
	case blockElements[name]:
		w.block("\n")
	}
}

// inTable writes what is in a table with rows.
func (w *plainWriter) inTable(tok xml.Token) {
	if t, ok := tok.(xml.CharData); ok {
		if w.cell != nil {
			w.cell.Write(t)
		} else if s := strings.Join(strings.Fields(string(t)), " "); s != "" {
			// A caption, for one.
			w.b.WriteString(s)
			w.row = true
		}
		return
	}
	name, start := tag(tok)
	switch {
	case name == "table" && start:
		w.tables++
	case name == "table":
		w.tables--
	}
	switch {
	case w.tables == 0:
		w.endRow()
		w.atBreak = true
	case w.tables == 1 && name == "tr" && start:
		w.endRow()
	case w.tables == 1 && (name == "td" || name == "th"):
		w.endCell()
		if start {
			if w.cells > 0 {
				w.b.WriteString(cellEnd)
			} else if w.row {
				w.b.WriteString(rowEnd)
			}
			w.cells++
			w.cell, w.row = &strings.Builder{}, true
		}
	case w.cell != nil && (blockElements[name] || name == "br" || name == "tr" || name == "td" || name == "th"):
		w.cell.WriteByte(' ')
	}
}

func (w *plainWriter) endCell() {
	if w.cell != nil {
		w.b.WriteString(strings.Join(strings.Fields(w.cell.String()), " "))
		w.cell = nil
	}
}

func (w *plainWriter) endRow() {
	w.endCell()
	if w.row {
		w.b.WriteString(rowEnd)
	}
	w.cells, w.row = 0, false
}
