package richedit

import (
	"encoding/binary"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gio/v2"

	"github.com/one337/murmel/internal/logerr"
	"github.com/one337/murmel/internal/ui/gfileio"
	"github.com/one337/murmel/internal/ui/richtext"
)

// Spreadsheets offer copied cells as a picture, as HTML and as text, web
// browsers as HTML and as text. The editor takes the table from the HTML.

const htmlType = "text/html"

// maxPastedHTML is how much HTML is read for a table. The largest table
// Murmel shows has a small part of it.
const maxPastedHTML = 1 << 20

// takesHTML reports whether a paste may bring a table. A cell takes the
// text of one, as it cannot hold another table.
func (e *Editor) takesHTML() bool {
	return e.editable() && e.outer.Value() == nil && e.view.Clipboard().Formats().ContainMIMEType(htmlType)
}

// pasteHTML pastes the clipboard's table, or its text where there can be
// none and for a single cell; without cells it starts the paste again.
func (e *Editor) pasteHTML() {
	ws := e.self
	clip := e.view.Clipboard()
	ctx := gfileio.ForWidget(e.view)
	done := func(data []byte, err error) {
		e := ws.Value()
		if e == nil || ctx.Err() != nil || !e.editable() {
			return
		}
		if err != nil {
			slog.Info("editor: copied HTML not read", "err", logerr.Cause(err))
		}
		html := decodeHTML(data)
		switch lines := pastedLines(html); {
		case !hasCells(html):
			e.pasteAgain = true
			e.view.Emit("paste-clipboard")
			e.pasteAgain = false
		case lines != nil && e.formats():
			e.insertPasted(lines)
		default:
			e.buffer.PasteClipboard(clip, nil, true)
		}
	}
	clip.ReadAsync(ctx, []string{htmlType}, 0, func(res gio.AsyncResulter) {
		_, stream, err := clip.ReadFinish(res)
		if err != nil {
			done(nil, err)
			return
		}
		gfileio.LoadStream(ctx, stream, maxPastedHTML, done)
	})
}

// insertPasted inserts lines in place of the selection, as one step.
func (e *Editor) insertPasted(lines []Line) {
	var text strings.Builder
	var tables []copiedWidget
	for i, l := range lines {
		if i > 0 {
			text.WriteByte('\n')
		}
		if l.Kind == FixedLine {
			tables = append(tables, copiedWidget{utf8.RuneCountInString(text.String()), l})
		} else {
			text.WriteString(textOf(l))
		}
	}
	e.buffer.BeginUserAction()
	e.buffer.DeleteSelection(true, true)
	if !e.hist.inStep() {
		e.checkpoint()
	}
	e.buffer.InsertInteractiveAtCursor(text.String(), true)
	if at := e.placesOf([]rune(text.String())); at != nil {
		e.insertWidgets(tables, at)
	}
	e.buffer.EndUserAction()
	e.view.ScrollMarkOnscreen(e.buffer.GetInsert())
}

// decodeHTML is the text of copied HTML: UTF-8, or UTF-16 with a byte order
// mark, which some browsers use.
func decodeHTML(data []byte) string {
	var order binary.ByteOrder
	switch {
	case len(data) < 2:
		return string(data)
	case data[0] == 0xff && data[1] == 0xfe:
		order = binary.LittleEndian
	case data[0] == 0xfe && data[1] == 0xff:
		order = binary.BigEndian
	default:
		return strings.TrimPrefix(string(data), "\ufeff")
	}
	units := make([]uint16, 0, len(data)/2)
	for b := data[2:]; len(b) >= 2; b = b[2:] {
		units = append(units, order.Uint16(b))
	}
	return string(utf16.Decode(units))
}

var (
	cellTag  = regexp.MustCompile(`(?i)<t[dh][\s/>]`)
	imageTag = regexp.MustCompile(`(?i)<img[\s/>]`)
)

// hasCells reports whether html is copied cells, and not an image that a
// page has in a table.
func hasCells(html string) bool {
	n := len(cellTag.FindAllStringIndex(html, 2))
	if n == 0 || !imageTag.MatchString(html) {
		return n > 0
	}
	return n > 1 && strings.TrimSpace(richtext.PlainText(html)) != ""
}

// pastedLines are the lines of copied html: its tables, and the text around
// them without formatting. nil if there is no table Murmel can show.
func pastedLines(html string) []Line {
	var lines []Line
	found := false
	for _, l := range Parse(html) {
		switch {
		case l.Kind == ImageLine:
		case l.Kind != FixedLine:
			lines = append(lines, Line{Runs: []Run{{Text: textOf(l)}}})
		default:
			if t := readTable(l.Raw); t == nil {
				lines = append(lines, asText(l.Raw)...)
			} else {
				lines = append(lines, Line{Kind: FixedLine, Raw: t.rewritten()})
				found = true
			}
		}
	}
	if !found {
		return nil
	}
	empty := func(l Line) bool { return l.Kind != FixedLine && strings.TrimSpace(textOf(l)) == "" }
	for empty(lines[0]) {
		lines = lines[1:]
	}
	for empty(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// asText are the lines of a table as text.
func asText(html string) []Line {
	var lines []Line
	for s := range strings.Lines(strings.Trim(richtext.PlainText(html), "\n")) {
		lines = append(lines, Line{Runs: []Run{{Text: strings.TrimRight(s, "\n")}}})
	}
	return lines
}

func textOf(l Line) string {
	var b strings.Builder
	for _, r := range l.Runs {
		b.WriteString(r.Text)
	}
	return b.String()
}

// rewritten is the table as Murmel makes one: its cells with their text,
// bold, italic, lines, links and lists, but without the fonts, colors and sizes of
// where it comes from.
func (t *table) rewritten() string {
	var b strings.Builder
	b.WriteString(newTableStart)
	row := -1
	for i, c := range t.shape.Cells {
		for ; row < c.Row; row++ {
			if row >= 0 {
				b.WriteString("</tr>")
			}
			b.WriteString("<tr>")
		}
		name := "td"
		if c.Header {
			name = "th"
		}
		b.WriteString("<" + name)
		if c.RowSpan > 1 {
			b.WriteString(` rowspan="` + strconv.Itoa(c.RowSpan) + `"`)
		}
		if c.ColumnSpan > 1 {
			b.WriteString(` colspan="` + strconv.Itoa(c.ColumnSpan) + `"`)
		}
		content := cellHTML(cellLines(t.cell(i)))
		b.WriteString(alignOf(c, c.Header) + ">" + content + "</" + name + ">")
	}
	for ; row < t.shape.Rows; row++ {
		b.WriteString("</tr>")
		if row+1 < t.shape.Rows {
			b.WriteString("<tr>")
		}
	}
	return b.String() + "</table>"
}

// CleanTable is the table in html as Murmel makes one (see rewritten), "" if
// there is none.
func CleanTable(html string) string {
	t := readTable(html)
	if t == nil {
		return ""
	}
	return t.rewritten()
}

// cellLines is what is in a pasted cell, a table there as text.
func cellLines(html string) []Line {
	var lines []Line
	for _, l := range Parse("<p>" + html + "</p>") {
		switch l.Kind {
		case ImageLine:
		case FixedLine:
			lines = append(lines, asText(l.Raw)...)
		default:
			for i := range l.Runs {
				f := &l.Runs[i].Format
				f.Color, f.Size, f.Mono, f.Script = "", "", false, ""
			}
			lines = append(lines, l)
		}
	}
	blank := func(l Line) bool { return strings.TrimSpace(textOf(l)) == "" }
	for len(lines) > 0 && blank(lines[0]) {
		lines = lines[1:]
	}
	for len(lines) > 0 && blank(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	return slices.Clip(lines)
}
