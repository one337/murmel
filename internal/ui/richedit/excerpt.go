package richedit

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/one337/murmel/internal/ui/richtext"
)

// An excerpt is the selected part of a text on its way to another of
// Murmel's texts. It goes there as HTML and is read like a received message,
// whoever put it on the clipboard. HTML drops spaces at the start and
// end of a line and empty lines at both ends, which matter here: in an excerpt
// characters that no text has stand for them.
const (
	excerptSpace = "\ufdd0"
	excerptTab   = "\ufdd1"
	excerptEmpty = "\ufdd2"
)

var (
	packSpaces   = strings.NewReplacer(" ", excerptSpace, "\t", excerptTab)
	unpackSpaces = strings.NewReplacer(excerptSpace, " ", excerptTab, "\t", excerptEmpty, "")
)

func packExcerpt(lines []Line) string {
	lines = slices.Clone(lines)
	for i := range lines {
		l := &lines[i]
		if l.Kind == ImageLine || l.Kind == FixedLine {
			continue
		}
		if textOf(*l) == "" {
			l.Runs = []Run{{Text: excerptEmpty}}
			continue
		}
		l.Runs = slices.Clone(l.Runs)
		for j := range l.Runs {
			l.Runs[j].Text = packSpaces.Replace(l.Runs[j].Text)
		}
	}
	return HTML(lines)
}

func readExcerpt(s string) []Line {
	lines := Parse(s)
	for i := range lines {
		l := &lines[i]
		l.origin = 0
		for j := range l.Runs {
			l.Runs[j].Text = unpackSpaces.Replace(l.Runs[j].Text)
		}
		l.Runs = slices.DeleteFunc(l.Runs, func(r Run) bool { return r.Text == "" })
	}
	return lines
}

// PlainText is lines as text for other programs: list items with their
// markers, those of inner lists further in, and tables with tabs between their cells.
func PlainText(lines []Line) string { return plainText(lines, Markers(lines)) }

func plainText(lines []Line, markers []string) string {
	var b strings.Builder
	for i, l := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		switch l.Kind {
		case ItemLine:
			b.WriteString(strings.Repeat("  ", l.Depth))
			if markers[i] != "" {
				b.WriteString(markers[i] + " ")
			}
		case FixedLine:
			b.WriteString(strings.Trim(richtext.PlainText(l.Raw), "\n"))
		}
		b.WriteString(strings.ReplaceAll(textOf(l), ItemBreak, "\n"))
	}
	return b.String()
}

// imageData is the content of an embedded image.
var imageData = regexp.MustCompile(`(?i)(data:image/[a-z0-9.+-]*;base64,)[^"'<>]+`)

// Excerpts makes excerpts of the message html (richtext.Options.Excerpt). It
// holds the text, not the images, which are not selected with it.
func Excerpts(html string) func(skip int, text string) (rich, plain string) {
	html = imageData.ReplaceAllString(html, "$1")
	return func(skip int, text string) (rich, plain string) {
		want := richtext.Letters(text)
		if want == "" {
			return "", ""
		}
		lines := Parse(html)
		c := cut{from: skip, to: skip + len([]rune(want))}
		c.lines(lines, Markers(lines))
		var got strings.Builder
		for _, l := range c.out {
			got.WriteString(richtext.Letters(textOf(l)))
		}
		if got.String() != want {
			return "", "" // shown otherwise than the editor reads it
		}
		if len(c.out) == 1 {
			plain = text
			if c.partly {
				c.out[0].Kind, c.out[0].Level, c.out[0].Item = ParaLine, 0, Item{}
			}
		} else {
			plain = plainText(c.out, c.markers)
		}
		c.edges(text)
		return packExcerpt(c.out), plain
	}
}

// cut takes the letters from up to, but not including, to out of lines. A
// letter is a character that is no white space: that is shown in other ways than it is
// written.
type cut struct {
	from, to int
	at       int // letters read
	out      []Line
	markers  []string
	partly   bool // the last line of out is not all of its line
}

func (c *cut) lines(lines []Line, markers []string) {
	for i, l := range lines {
		start := c.at
		switch {
		case start >= c.to:
			return
		case l.Kind == FixedLine:
			c.table(l)
			continue
		case l.Kind == ImageLine:
			continue // the selection ends before it
		}
		n := len([]rune(richtext.Letters(textOf(l))))
		c.at += n
		if c.at <= c.from {
			continue
		}
		marker := markers[i]
		c.partly = start < c.from || c.at > c.to
		if c.partly {
			l.Runs = cutRuns(l.Runs, max(c.from-start, 0), min(c.to-start, n))
			if start < c.from {
				marker = ""
			}
		}
		l.origin = 0
		c.out, c.markers = append(c.out, l), append(c.markers, marker)
	}
}

// table goes through a table; what is selected is in one of its cells.
func (c *cut) table(l Line) {
	t := readTable(l.Raw)
	if t == nil {
		c.at += len([]rune(richtext.Letters(richtext.PlainText(l.Raw))))
		return
	}
	for i := range t.cells {
		lines := Parse("<p>" + t.cell(i) + "</p>")
		c.lines(lines, Markers(lines))
	}
}

// cutRuns are the letters from up to to of runs with the white space between.
func cutRuns(runs []Run, from, to int) []Run {
	var out []Run
	at := 0
	for _, r := range runs {
		var text strings.Builder
		for _, ch := range r.Text {
			space := unicode.IsSpace(ch)
			if space && at > from && at < to || !space && at >= from && at < to {
				text.WriteRune(ch)
			}
			if !space {
				at++
			}
		}
		if r.Text = text.String(); r.Text != "" {
			out = append(out, r)
		}
	}
	return out
}

// edges gives the lines the white space that text starts and ends with.
func (c *cut) edges(text string) {
	trimmed := strings.TrimLeftFunc(text, unicode.IsSpace)
	before := text[:len(text)-len(trimmed)]
	after := trimmed[len(strings.TrimRightFunc(trimmed, unicode.IsSpace)):]
	first := &c.out[0]
	if before != "" && !strings.Contains(before, "\n") && !unicode.IsSpace([]rune(textOf(*first))[0]) {
		first.Runs = slices.Insert(slices.Clone(first.Runs), 0, Run{Text: before})
	}
	last := &c.out[len(c.out)-1]
	if end := []rune(textOf(*last)); after != "" && !strings.Contains(after, "\n") && !unicode.IsSpace(end[len(end)-1]) {
		last.Runs = append(slices.Clone(last.Runs), Run{Text: after})
	}
	if strings.Contains(before, "\n") {
		c.out = slices.Insert(c.out, 0, Line{})
	}
	if strings.Contains(after, "\n") {
		c.out = append(c.out, Line{})
	}
}

// taken are the lines of an excerpt as this field can take them. It has no images in
// a message or a cell, and no table in a cell: that becomes text.
func (e *Editor) taken(lines []Line) []Line {
	inCell := e.outer.Value() != nil
	images := e.imagePx > 0 && !inCell
	var out []Line
	for _, l := range lines {
		switch l.Kind {
		case ImageLine:
			if l, ok := takenImage(l); ok && images {
				out = append(out, l)
			}
		case FixedLine:
			t := readTable(l.Raw)
			switch {
			case t != nil && !inCell:
				out = append(out, Line{Kind: FixedLine, Raw: t.anew(cellTaste{looks: true, images: images})})
			case t == nil && isRule(l):
				if !inCell {
					out = append(out, Line{Kind: FixedLine, Raw: "<hr/>"})
				}
			default:
				out = append(out, asText(l.Raw)...)
			}
		default:
			out = append(out, l)
		}
	}
	return out
}

// takenImage is an image with what describes it; false if it is neither
// embedded nor on the web.
func takenImage(l Line) (Line, bool) {
	l.Attrs = slices.DeleteFunc(slices.Clone(l.Attrs), func(a Attr) bool {
		return !slices.Contains([]string{"src", "alt", "title", "width", "height"}, strings.ToLower(a.Name))
	})
	i := slices.IndexFunc(l.Attrs, func(a Attr) bool { return strings.EqualFold(a.Name, "src") })
	if i < 0 {
		return l, false
	}
	src := strings.ToLower(strings.TrimSpace(l.Attrs[i].Value))
	return l, strings.HasPrefix(src, "data:image/") || strings.HasPrefix(src, "https://") || strings.HasPrefix(src, "http://")
}

// isRule reports whether l is a separator line.
func isRule(l Line) bool { return strings.HasPrefix(strings.ToLower(l.Raw), "<hr") }
