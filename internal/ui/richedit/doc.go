// Package richedit is the text editor with formatting that Murmel's
// editors share.
//
// It works on a small document model: what the editor can produce.
// Paragraphs, headings and list items (list.go) hold runs of text with one
// formatting (format.go) and/or a link; images stand on their own line. Existing HTML is
// imported into it (anything else is shown as plain text). Saved is
// well-formed XML, which murmur requires for long or image-bearing text:
// the paragraphs that were changed anew, the others as they were loaded,
// with the formatting the model does not have (source.go, write.go).
// Tables are lines whose cells are edited each in a field of its own
// (tableedit.go); separator lines can only be deleted (fixed.go).
package richedit

import (
	"encoding/base64"
	"encoding/xml"
	"html"
	"net/http"
	"strconv"
	"strings"

	"github.com/one337/murmel/internal/ui/richtext"
)

// Kind is what a line is.
type Kind uint8

// The kinds of lines.
const (
	ParaLine Kind = iota
	HeadingLine
	ItemLine
	ImageLine
	// FixedLine is a table or a separator line, kept as its HTML.
	FixedLine
)

// ItemBreak is a line break inside a list item: Unicode's line separator,
// which text views show as a new line of the same paragraph, with the
// item's indentation. HTML writes it as <br/>.
const ItemBreak = "\u2028"

// Run is text with one formatting. In a list item, ItemBreak stands for a
// line break within the item.
type Run struct {
	Text string
	Format
	Link string
}

// Line is a paragraph, heading, list item, image, table or separator line.
type Line struct {
	Kind Kind
	// Level is a heading's level as read from HTML when it is not 2 (h1,
	// h3–h6); 0 is h2, the level Murmel gives a heading. It is written
	// back as it was.
	Level int
	Item  // ItemLine
	Runs  []Run
	Image []byte // ImageLine: the encoded image file, nil if it could not be read
	// Attrs are the attributes of an image read from HTML, in their
	// order. Such an image is written back with exactly these attributes,
	// whether Murmel can show it or not; an image inserted in the editor
	// has none.
	Attrs []Attr
	Raw   string // FixedLine: its HTML, well-formed
	// origin is the line of the loaded HTML this one is, counted from 1; 0
	// for a line made in the editor. A changed line may still have one.
	origin int
}

// Attr is an attribute of an HTML element.
type Attr struct{ Name, Value string }

// Parse imports Mumble HTML into lines.
func Parse(s string) []Line {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	if !strings.Contains(s, "<") {
		var lines []Line
		for l := range strings.SplitSeq(html.UnescapeString(s), "\n") {
			lines = append(lines, Line{Runs: []Run{{Text: l}}})
		}
		return trimLines(lines)
	}
	return parse(richtext.Tidy(s)).lines
}

type parser struct {
	lines []Line
	// spans are the places of lines in the HTML; at is where the token
	// being read starts and ends.
	spans   []span
	at      span
	cur     Line
	curAt   span
	root    *node // the elements read
	deepest int   // how deep they are nested
	formats []styled
	links   []string
	lists   []listInfo
	skip    int
	space   bool // a collapsed whitespace is pending
	spaceIn Run  // what it was written in
	// image: the line on the screen holds an image, which is a line of
	// its own here; a line break after it only ends that line.
	image bool
	// broken: the last thing read is a line break after text or an image.
	// Right before a block or its end it leaves an empty line, as in
	// clients built on Qt.
	broken bool
	// fixed is the open table or separator line.
	fixed *node
}

func (p *parser) link() string {
	if len(p.links) == 0 {
		return ""
	}
	return p.links[len(p.links)-1]
}

func (p *parser) text(s string) {
	// HTML whitespace collapsing. A collapsed space stays in the element
	// it was written in: one from this text goes with it, one left over
	// from the text before stays there. So "<a>Wiki</a> lesen" keeps its
	// space outside the link, and "<u>a</u> <s>b</s>" has one that is neither.
	var b strings.Builder
	here := false // the pending space was written in this text
	for _, r := range s {
		if r == ' ' || r == '\n' || r == '\t' || r == '\r' {
			p.space, here = true, true
			p.spaceIn = Run{Text: " ", Format: besides(p.format(), p.link()), Link: p.link()}
			continue
		}
		if p.space {
			n := len(p.cur.Runs)
			switch {
			case b.Len() == 0 && n > 0 && strings.HasSuffix(p.cur.Runs[n-1].Text, ItemBreak):
				// None at the start of a line.
			case b.Len() > 0, here && n > 0:
				b.WriteByte(' ')
			case n > 0:
				p.addRun(p.spaceIn)
			}
		}
		p.space, here = false, false
		b.WriteRune(r)
	}
	if b.Len() == 0 {
		return
	}
	p.image, p.broken = false, false
	p.addText(b.String())
}

// addText adds s to the current line in the formatting that applies.
func (p *parser) addText(s string) {
	if len(p.cur.Runs) == 0 {
		p.curAt.from = p.at.from
	}
	p.curAt.to = p.at.to
	p.addRun(Run{Text: s, Format: besides(p.format(), p.link()), Link: p.link()})
}

// addRun adds run to the line, to the run before if that is formatted alike.
func (p *parser) addRun(run Run) {
	if n := len(p.cur.Runs); n > 0 {
		last := &p.cur.Runs[n-1]
		if last.Format == run.Format && last.Link == run.Link {
			last.Text += run.Text
			return
		}
	}
	p.cur.Runs = append(p.cur.Runs, run)
}

// add appends a line read at the place at.
func (p *parser) add(l Line, at span) {
	p.lines = append(p.lines, l)
	p.spans = append(p.spans, at)
}

// breakLine ends the current line (if it has content) and starts a
// paragraph.
func (p *parser) breakLine() {
	p.cur.trimBreaks()
	if len(p.cur.Runs) > 0 {
		p.add(p.cur, p.curAt)
	}
	p.cur = Line{}
	p.space = false
}

// breakBlock ends the current line at the start or end of a block.
func (p *parser) breakBlock() {
	empty := p.broken && p.cur.Kind != ItemLine
	p.breakLine()
	if empty {
		p.add(Line{}, span{p.at.from, p.at.from})
	}
	p.image, p.broken = false, false
}

// breakInItem ends the current line at the start or end of a paragraph or the
// like, unless that is at the start of a list item: then the line is still the
// item's.
func (p *parser) breakInItem() {
	if p.cur.Kind == ItemLine && len(p.cur.Runs) == 0 {
		return
	}
	p.breakBlock()
}

// lineBreak reads a <br>. On a line with text or an image it ends the
// line; otherwise it is an empty line. In a list item it stays part of the
// item, except at the item's start and end.
func (p *parser) lineBreak() {
	if p.cur.Kind == ItemLine {
		p.addText(ItemBreak)
		p.space = false
		return
	}
	if len(p.cur.Runs) > 0 || p.image {
		p.broken = true
	} else {
		p.add(Line{}, span{p.at.from, p.at.from})
	}
	p.breakLine()
	p.image = false
}

// trimBreaks takes line breaks off the start and end of a list item.
func (l *Line) trimBreaks() {
	for len(l.Runs) > 0 {
		if l.Runs[0].Text = strings.TrimLeft(l.Runs[0].Text, ItemBreak); l.Runs[0].Text != "" {
			break
		}
		l.Runs = l.Runs[1:]
	}
	for n := len(l.Runs); n > 0; n = len(l.Runs) {
		if l.Runs[n-1].Text = strings.TrimRight(l.Runs[n-1].Text, ItemBreak); l.Runs[n-1].Text != "" {
			break
		}
		l.Runs = l.Runs[:n-1]
	}
}

func (p *parser) start(t xml.StartElement) {
	defer p.openFormat(t) // a heading begins first
	switch name := strings.ToLower(t.Name.Local); name {
	case "script", "style", "head", "title":
		p.skip++
	case "a":
		href := strings.TrimSpace(attrOf(t, "href"))
		if !richtext.SafeLink(href) {
			href = ""
		}
		p.links = append(p.links, href)
	case "h1", "h2", "h3", "h4", "h5", "h6":
		p.breakBlock()
		p.cur.Kind = HeadingLine
		if level := int(name[1] - '0'); level != 2 {
			p.cur.Level = level
		}
	case "li":
		p.breakBlock()
		p.cur.Kind, p.cur.Item = ItemLine, p.startItem(t)
	case "br":
		p.lineBreak()
	case "ul", "ol":
		p.breakBlock()
		outer := 0
		if n := len(p.lists); n > 0 {
			outer = p.lists[n-1].level
		}
		p.lists = append(p.lists, readList(t, outer))
	case "p", "div", "table", "tr", "blockquote", "pre", "center", "hr":
		p.breakInItem()
	case "img":
		src := attrOf(t, "src")
		if strings.TrimSpace(src) == "" {
			break
		}
		data, _ := richtext.DecodeDataURI(src)
		attrs := make([]Attr, 0, len(t.Attr))
		for _, a := range t.Attr {
			name := a.Name.Local
			if a.Name.Space != "" {
				name = a.Name.Space + ":" + name
			}
			attrs = append(attrs, Attr{Name: name, Value: a.Value})
		}
		p.breakLine()
		p.add(Line{Kind: ImageLine, Image: data, Attrs: attrs}, p.at)
		p.image, p.broken = true, false
	}
}

func (p *parser) end(name string) {
	p.closeFormat(name)
	switch name {
	case "script", "style", "head", "title":
		if p.skip > 0 {
			p.skip--
		}
	case "a":
		if len(p.links) > 0 {
			p.links = p.links[:len(p.links)-1]
		}
	case "ul", "ol":
		p.breakBlock()
		if n := len(p.lists); n > 0 {
			p.lists = p.lists[:n-1]
		}
	case "h1", "h2", "h3", "h4", "h5", "h6", "li":
		p.breakBlock()
	case "p", "div", "table", "tr", "blockquote", "pre", "center":
		p.breakInItem()
	}
}

func attrOf(t xml.StartElement, name string) string {
	for _, a := range t.Attr {
		if strings.EqualFold(a.Name.Local, name) {
			return a.Value
		}
	}
	return ""
}

// trimLines drops empty lines at both ends.
func trimLines(lines []Line) []Line {
	from, to := trimmed(lines)
	return lines[from:to]
}

// trimmed is what is left of lines without the empty ones at both ends.
func trimmed(lines []Line) (from, to int) {
	to = len(lines)
	for from < to && lines[from].empty() {
		from++
	}
	for from < to && lines[to-1].empty() {
		to--
	}
	return from, to
}

func (l Line) empty() bool {
	if l.Kind == ImageLine || l.Kind == FixedLine {
		return false
	}
	for _, r := range l.Runs {
		if strings.TrimSpace(r.Text) != "" {
			return false
		}
	}
	return true
}

// HTML writes lines as well-formed HTML/XML.
func HTML(lines []Line) string {
	var b strings.Builder
	for i := 0; i < len(lines); {
		if lines[i].Kind == ItemLine {
			list, n := ListsHTML(lines[i:], runsHTML)
			b.WriteString(list)
			i += n
			continue
		}
		b.WriteString(lines[i].html())
		i++
	}
	return b.String()
}

// html is a line that is no list item.
func (l Line) html() string {
	switch l.Kind {
	case FixedLine:
		return l.Raw
	case ImageLine:
		if len(l.Attrs) > 0 {
			var b strings.Builder
			b.WriteString("<img")
			for _, a := range l.Attrs {
				b.WriteString(" " + a.Name + `="` + html.EscapeString(a.Value) + `"`)
			}
			b.WriteString("/>")
			return b.String()
		}
		mime := http.DetectContentType(l.Image)
		if !strings.HasPrefix(mime, "image/") {
			mime = "image/png"
		}
		return `<img src="data:` + mime + `;base64,` + base64.StdEncoding.EncodeToString(l.Image) + `"/>`
	case HeadingLine:
		h := "h2"
		if l.Level >= 1 && l.Level <= 6 {
			h = "h" + strconv.Itoa(l.Level)
		}
		return "<" + h + ">" + runsHTML(l.Runs) + "</" + h + ">"
	default:
		if l.empty() {
			// A paragraph of its own: a bare <br/> after an image only ends
			// the image's line.
			return "<p><br/></p>"
		}
		return "<p>" + runsHTML(l.Runs) + "</p>"
	}
}

func runsHTML(runs []Run) string {
	var b strings.Builder
	for _, r := range runs {
		if r.Text == "" {
			continue
		}
		t := strings.ReplaceAll(html.EscapeString(r.Text), ItemBreak, "<br/>")
		start, end := Tags(r.Format)
		t = start + t + end
		if r.Link != "" {
			t = `<a href="` + html.EscapeString(r.Link) + `">` + t + "</a>"
		}
		b.WriteString(t)
	}
	return b.String()
}
