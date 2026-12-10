package chat

import (
	"html"
	"strings"

	"github.com/one337/murmel/internal/ui/richtext"
)

// span is a run of composer text with uniform formatting.
type span struct {
	text         string
	bold, italic bool
}

// spansToHTML serializes composer spans into the HTML subset Mumble
// clients render: escaped text, <b>/<i> for formatting, <br/> for line
// breaks, <a> around addresses. Adjacent spans with the same formatting merge. The output is
// well-formed XML: servers parse long messages (images) as XML and drop
// them when that fails.
func spansToHTML(spans []span) string {
	var b strings.Builder
	open := span{}
	closeTags := func() {
		if open.italic {
			b.WriteString("</i>")
		}
		if open.bold {
			b.WriteString("</b>")
		}
		open = span{}
	}
	for _, s := range spans {
		if s.text == "" {
			continue
		}
		if s.bold != open.bold || s.italic != open.italic {
			closeTags()
			if s.bold {
				b.WriteString("<b>")
			}
			if s.italic {
				b.WriteString("<i>")
			}
			open = span{bold: s.bold, italic: s.italic}
		}
		lines := strings.Split(s.text, "\n")
		for i, line := range lines {
			if i > 0 {
				b.WriteString("<br/>")
			}
			writeLine(&b, line)
		}
	}
	closeTags()
	return b.String()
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

// trimSpans removes leading and trailing whitespace across the spans.
func trimSpans(spans []span) []span {
	for len(spans) > 0 {
		t := strings.TrimLeft(spans[0].text, " \t\n")
		if t != "" {
			spans[0].text = t
			break
		}
		spans = spans[1:]
	}
	for len(spans) > 0 {
		last := len(spans) - 1
		t := strings.TrimRight(spans[last].text, " \t\n")
		if t != "" {
			spans[last].text = t
			break
		}
		spans = spans[:last]
	}
	return spans
}
