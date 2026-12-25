package chat

import (
	"cmp"
	"html"
	"slices"
	"strconv"
	"strings"

	"github.com/one337/murmel/internal/ui/richedit"
	"github.com/one337/murmel/internal/ui/richtext"
)

// span is a run of composer text with uniform formatting.
type span struct {
	text   string
	format richedit.Format
	// link is the address the text links to, "" for none.
	link string
}

// messageHTML writes the lines of the message field as a message.
// Paragraphs are lines of text, not <p>: that is what clients send, and
// shorter, as servers limit the length with the tags. Only headings, lists
// and tables are elements of their own. Images do not occur in the field.
func messageHTML(lines []richedit.Line) string {
	var b strings.Builder
	for i := 0; i < len(lines); {
		switch lines[i].Kind {
		case richedit.HeadingLine:
			h := "h" + strconv.Itoa(cmp.Or(lines[i].Level, 2))
			b.WriteString("<" + h + ">" + spansToHTML(runSpans(nil, lines[i].Runs)) + "</" + h + ">")
			i++
		case richedit.ItemLine:
			list, n := richedit.ListsHTML(lines[i:], func(runs []richedit.Run) string { return spansToHTML(runSpans(nil, runs)) })
			b.WriteString(list)
			i += n
		case richedit.FixedLine:
			b.WriteString(lines[i].Raw)
			i++
		default:
			var spans []span
			first := i
			for ; i < len(lines) && lines[i].Kind == richedit.ParaLine; i++ {
				if i > first {
					spans = append(spans, lineBreak(spans))
				}
				spans = runSpans(spans, lines[i].Runs)
			}
			// After text, a line break right before a heading, list or table
			// is an empty line already, as clients built on Qt show it. Empty
			// lines alone need one break each.
			if i < len(lines) && !slices.ContainsFunc(lines[first:i], func(l richedit.Line) bool { return len(l.Runs) > 0 }) {
				spans = append(spans, lineBreak(spans))
			}
			b.WriteString(spansToHTML(spans))
		}
	}
	return b.String()
}

// lineBreak is a line break in the formatting of the text before it.
func lineBreak(before []span) span {
	s := span{text: "\n"}
	if n := len(before); n > 0 {
		s.format = before[n-1].format
	}
	return s
}

func runSpans(spans []span, runs []richedit.Run) []span {
	for _, r := range runs {
		spans = append(spans, span{text: strings.ReplaceAll(r.Text, richedit.ItemBreak, "\n"), format: r.Format, link: r.Link})
	}
	return spans
}

// messageText is the message without formatting; a table has tabs between
// its cells.
func messageText(lines []richedit.Line) string {
	var b strings.Builder
	markers := richedit.Markers(lines)
	for i, l := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		if l.Kind == richedit.ItemLine {
			b.WriteString(strings.Repeat("  ", l.Depth))
			if markers[i] != "" {
				b.WriteString(markers[i] + " ")
			}
		}
		if l.Kind == richedit.FixedLine {
			b.WriteString(strings.Trim(richtext.PlainText(l.Raw), "\n"))
		}
		for _, r := range l.Runs {
			b.WriteString(strings.ReplaceAll(r.Text, richedit.ItemBreak, "\n"))
		}
	}
	return b.String()
}

// spansToHTML serializes composer spans into the HTML subset Mumble
// clients render: escaped text, the tags of its formatting, <br/> for line
// breaks, <a> around links and addresses. Adjacent spans with the same
// formatting merge. The output is well-formed XML: servers parse long
// messages (images) as XML and drop them when that fails.
func spansToHTML(spans []span) string {
	var b strings.Builder
	var open richedit.Format
	end := "" // the tags that close it
	for _, s := range spans {
		if s.text == "" {
			continue
		}
		if s.format != open {
			b.WriteString(end)
			var start string
			start, end = richedit.Tags(s.format)
			b.WriteString(start)
			open = s.format
		}
		if s.link != "" {
			b.WriteString(`<a href="` + html.EscapeString(s.link) + `">` + html.EscapeString(s.text) + `</a>`)
			continue
		}
		lines := strings.Split(s.text, "\n")
		for i, line := range lines {
			if i > 0 {
				b.WriteString("<br/>")
			}
			writeLine(&b, line)
		}
	}
	return b.String() + end
}

// writeLine writes one line of text escaped; addresses a click may open
// become links, as the official client sends them.
func writeLine(b *strings.Builder, line string) {
	at := 0
	for _, r := range richtext.Addresses(line) {
		b.WriteString(html.EscapeString(line[at:r[0]]))
		addr := html.EscapeString(line[r[0]:r[1]])
		b.WriteString(`<a href="` + addr + `">` + addr + `</a>`)
		at = r[1]
	}
	b.WriteString(html.EscapeString(line[at:]))
}

// trimMessage drops white space and empty lines at both ends of the
// message. It changes the lines' runs. A table without any text or image is
// nothing there.
func trimMessage(lines []richedit.Line) []richedit.Line {
	for len(lines) > 0 && !isTable(lines[0]) {
		l := &lines[0]
		for len(l.Runs) > 0 {
			if l.Runs[0].Text = strings.TrimLeft(l.Runs[0].Text, " \t\n"+richedit.ItemBreak); l.Runs[0].Text != "" {
				break
			}
			l.Runs = l.Runs[1:]
		}
		if len(l.Runs) > 0 {
			break
		}
		lines = lines[1:]
	}
	for len(lines) > 0 && !isTable(lines[len(lines)-1]) {
		l := &lines[len(lines)-1]
		for n := len(l.Runs); n > 0; n = len(l.Runs) {
			if l.Runs[n-1].Text = strings.TrimRight(l.Runs[n-1].Text, " \t\n"+richedit.ItemBreak); l.Runs[n-1].Text != "" {
				break
			}
			l.Runs = l.Runs[:n-1]
		}
		if len(l.Runs) > 0 {
			break
		}
		lines = lines[:len(lines)-1]
	}
	return lines
}

// isTable reports whether l is a table with something in it.
func isTable(l richedit.Line) bool {
	return l.Kind == richedit.FixedLine && (strings.TrimSpace(richtext.PlainText(l.Raw)) != "" || strings.Contains(l.Raw, "<img"))
}
