package richedit

import (
	"encoding/xml"
	"sort"
	"strings"

	"github.com/one337/murmel/internal/ui/richtext"
)

// source is a description as it was loaded: its HTML and which part of it
// each line came from. Lines the user leaves alone are saved as that part,
// with all the formatting the editor does not know (write).
type source struct {
	html   string // well-formed (richtext.Tidy)
	lines  []Line
	pieces []piece
	// envelope is the head of a whole document before its first piece:
	// its type, its styles and the start of its body.
	envelope span
}

// span is a place in the HTML: from up to, but not including, to.
type span struct{ from, to int }

// piece is a part of the HTML that is kept or written anew as a whole: a
// paragraph, a heading, a list item, or a line of text outside of these.
// Usually it is one line; a paragraph with line breaks is more.
type piece struct {
	span
	first, lines int   // its lines in source.lines
	in           *node // the element around it
	inline       bool  // text outside of a paragraph: <br/> parts it from its neighbours
	blank        bool  // an empty line outside of a paragraph, no HTML of its own
}

// node is an element of the HTML, or text (without a name).
type node struct {
	span
	name     string // lower case
	inner    span   // between its tags
	parent   *node
	children []*node
	depth    int
	// breaks: it is a block, a line break or an image, or has one in it;
	// blocks: it has a block in it.
	breaks, blocks bool
	// block is the innermost element here or further out that has nothing
	// but wrappers around it and is one itself.
	block *node
	list  listInfo // of a list
}

// How deep elements may be nested, and how many lines there may be, for the
// HTML to be kept.
const (
	maxDepth = 200
	maxLines = 5000
)

// blockElements end the line before them and their own last one.
var blockElements = map[string]bool{
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "li": true, "p": true, "div": true,
	"ul": true, "ol": true, "table": true, "tr": true, "blockquote": true, "pre": true, "center": true, "hr": true,
}

// wrappers hold paragraphs. What is written anew stays inside them, so a
// centred text stays centred and an item stays in its list.
var wrappers = map[string]bool{
	"html": true, "body": true, "div": true, "center": true, "blockquote": true, "ul": true, "ol": true,
}

// wholeElements are one piece with all that is in them.
var wholeElements = map[string]bool{
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "li": true, "p": true, "pre": true, "table": true, "hr": true,
}

var skippedElements = map[string]bool{"script": true, "style": true, "head": true, "title": true}

func isList(n *node) bool { return n.name == "ul" || n.name == "ol" }

// parse reads well-formed HTML.
func parse(s string) *parser {
	p := &parser{root: &node{span: span{0, len(s)}, inner: span{0, len(s)}}}
	p.root.block = p.root
	d := xml.NewDecoder(strings.NewReader(s))
	d.CharsetReader = richtext.SameCharset
	in := p.root
	for {
		p.at.from = int(d.InputOffset())
		tok, err := d.Token()
		if tok == nil || err != nil {
			break
		}
		p.at.to = int(d.InputOffset())
		if p.fixed != nil && (in != p.fixed || !isEnd(tok)) {
			// What is in a table stays as it is; only the elements count.
			switch t := tok.(type) {
			case xml.StartElement:
				in = &node{name: strings.ToLower(t.Name.Local), parent: in, depth: in.depth + 1}
				p.deepest = max(p.deepest, in.depth)
			case xml.EndElement:
				in = in.parent
			}
			continue
		}
		switch t := tok.(type) {
		case xml.CharData:
			if p.skip == 0 {
				p.text(string(t))
				if strings.TrimLeft(string(t), " \n\t\r") != "" {
					in.children = append(in.children, &node{span: p.at})
				}
			}
		case xml.StartElement:
			n := &node{span: p.at, name: strings.ToLower(t.Name.Local), inner: span{p.at.to, p.at.to}, parent: in, depth: in.depth + 1}
			n.breaks = blockElements[n.name] || n.name == "br" || n.name == "img"
			n.block = in.block
			if in.block == in && wrappers[n.name] {
				n.block = n
			}
			in.children = append(in.children, n)
			in = n
			p.deepest = max(p.deepest, n.depth)
			if isFixed(n, s) {
				p.breakBlock()
				p.fixed = n
				continue
			}
			p.start(t)
			if isList(n) {
				n.list = p.lists[len(p.lists)-1]
			}
		case xml.EndElement:
			if out := in.parent; out != nil {
				in.inner.to, in.to = p.at.from, p.at.to
				out.breaks = out.breaks || in.breaks
				out.blocks = out.blocks || in.blocks || blockElements[in.name]
				if in == p.fixed {
					at := span{in.from, in.to}
					p.add(Line{Kind: FixedLine, Raw: s[at.from:at.to]}, at)
					p.fixed, in = nil, out
					continue
				}
				in = out
			}
			p.end(strings.ToLower(t.Name.Local))
		}
	}
	p.at = span{len(s), len(s)}
	p.breakLine()
	numberItems(p.lines)
	from, to := trimmed(p.lines)
	p.lines, p.spans = p.lines[from:to], p.spans[from:to]
	return p
}

func isEnd(tok xml.Token) bool { _, ok := tok.(xml.EndElement); return ok }

// isFixed reports whether n, which starts in the well-formed html, is a
// table or a separator line of its own, not one inside an item, a heading
// or the like. A table Murmel shows as text is not: its text can be edited.
func isFixed(n *node, html string) bool {
	if n.name != "table" && n.name != "hr" {
		return false
	}
	for o := n.parent; o != nil; o = o.parent {
		if wholeElements[o.name] && o.name != "p" || skippedElements[o.name] {
			return false
		}
	}
	return n.name == "hr" || tableOf(html[n.from:]) != nil
}

// tableOf is the table that html starts with, nil if Murmel shows it as
// text.
func tableOf(html string) *richtext.Table {
	d := xml.NewDecoder(strings.NewReader(html))
	d.CharsetReader = richtext.SameCharset
	if _, err := d.Token(); err != nil { // its start tag
		return nil
	}
	for depth := 1; depth > 0; {
		switch tok, _ := d.Token(); tok.(type) {
		case nil:
			return nil
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		}
	}
	for _, b := range richtext.Parse(html[:d.InputOffset()]) {
		if b.Table != nil {
			return b.Table
		}
	}
	return nil
}

// readSource reads a description; nil if it has no formatting to keep.
func readSource(html string) *source {
	if !strings.Contains(html, "<") {
		return nil
	}
	s := &source{html: richtext.Tidy(html)}
	p := parse(s.html)
	s.lines = p.lines
	if p.deepest > maxDepth || len(p.lines) > maxLines {
		return nil
	}
	c := &cutter{source: s, spans: p.spans}
	c.children(p.root)
	for i := range s.lines {
		s.lines[i].origin = i + 1
	}
	if c.failed || c.next != len(s.lines) || len(s.pieces) == 0 {
		return nil
	}
	s.envelope = envelope(p.root, s.pieces[0].from)
	return s
}

// envelope is what comes before the first piece at from if it matters to
// others too: up to the start of the body, or the last style.
func envelope(root *node, from int) span {
	var end int
	for _, n := range root.children {
		switch {
		case n.from >= from:
		case n.name == "html":
			end = n.inner.from
			for _, c := range n.children {
				if c.from < from && c.name == "body" {
					end = c.inner.from
				} else if c.to <= from && skippedElements[c.name] {
					end = c.to
				}
			}
		case n.name == "body":
			end = n.inner.from
		case n.to <= from && skippedElements[n.name]:
			end = n.to
		}
	}
	return span{0, end}
}

// cutter cuts a source into pieces.
type cutter struct {
	*source
	spans  []span
	next   int  // the first line without a piece
	failed bool // a line does not fit into a piece
}

// children cuts what is in n.
func (c *cutter) children(n *node) {
	run := span{-1, -1} // text between line breaks and blocks
	endRun := func() {
		if run.from >= 0 {
			c.piece(piece{span: run, in: n, inline: true})
			run.from = -1
		}
	}
	for _, ch := range n.children {
		switch {
		case skippedElements[ch.name]:
		case !ch.breaks || ch.name == "img" || !blockElements[ch.name] && ch.name != "br" && c.crossed(ch.span):
			if run.from < 0 {
				c.blanks(ch.from, n)
				run.from = ch.from
			}
			run.to = ch.to
		case ch.name == "br":
			endRun()
			c.blanks(ch.from, n)
		case wholeElements[ch.name] && (ch.name != "p" || !ch.blocks):
			endRun()
			c.blanks(ch.from, n)
			c.piece(piece{span: ch.span, in: n})
		default:
			endRun()
			c.blanks(ch.from, n)
			c.children(ch)
		}
	}
	endRun()
	c.blanks(n.inner.to, n)
}

// crossed reports whether a line goes on over the start or the end of at.
func (c *cutter) crossed(at span) bool {
	for _, edge := range []int{at.from, at.to} {
		i := sort.Search(len(c.spans), func(i int) bool { return c.spans[i].to > edge })
		if i < len(c.spans) && c.spans[i].from < edge {
			return true
		}
	}
	return false
}

// blanks makes the empty lines up to the place at pieces.
func (c *cutter) blanks(at int, in *node) {
	for c.next < len(c.spans) && c.spans[c.next].from == c.spans[c.next].to && c.spans[c.next].from <= at {
		c.pieces = append(c.pieces, piece{span: c.spans[c.next], first: c.next, lines: 1, in: in, inline: true, blank: true})
		c.next++
	}
}

// piece adds p with the lines that lie in it, if there are any.
func (c *cutter) piece(p piece) {
	p.first = c.next
	for c.next < len(c.spans) && c.spans[c.next].from < p.to {
		c.failed = c.failed || c.spans[c.next].from < p.from || c.spans[c.next].to > p.to
		c.next++
	}
	if p.lines = c.next - p.first; p.lines > 0 {
		c.pieces = append(c.pieces, p)
	}
}
