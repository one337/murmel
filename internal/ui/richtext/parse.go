// Package richtext renders the HTML subset Mumble uses for messages and
// channel descriptions as GTK widgets: formatted paragraphs (Pango
// markup) and embedded images. Only inline formatting, links with safe
// schemes and data: images survive; remote images are never fetched (a
// privacy leak to whoever hosts them) and everything else becomes text.
package richtext

import (
	"encoding/base64"
	"encoding/xml"
	"html"
	"net/url"
	"slices"
	"strings"
)

// maxImageBytes bounds one decoded embedded image.
const maxImageBytes = 4 << 20

// maxRules is how many separator lines of a message are shown; further ones
// only start a new line.
const maxRules = 100

// Block is one paragraph (Markup), one embedded image (Image), a table or a
// separator line (Rule).
type Block struct {
	Markup string // Pango markup; "" for anything but a paragraph
	Image  []byte // decoded image file (PNG, JPEG, …)
	kind   string // how the image's data URL begins, up to the data
	// Missing is an image that is not in the message or cannot be read.
	Missing *MissingImage
	Table   *Table
	Rule    bool
	// Links are the links in Markup with the text they show.
	Links []Link
	// List is the list whose item the block is part of, nil outside of one;
	// the first block of an item has its Marker ("•", "2.").
	List   *List
	Marker string
}

// inline maps HTML elements to Pango markup tags. Sizes, colours and what is
// written as a style are in look.
var inline = map[string]string{
	"b": "b", "strong": "b",
	"i": "i", "em": "i", "cite": "i", "var": "i",
	"u": "u", "ins": "u",
	"s": "s", "strike": "s", "del": "s",
	"code": "tt", "tt": "tt", "kbd": "tt", "samp": "tt",
	"sub": "sub", "sup": "sup",
	"h1": "b", "h2": "b", "h3": "b", "h4": "b", "h5": "b", "h6": "b",
}

// block elements start and end on their own line.
var block = map[string]bool{
	"p": true, "div": true, "ul": true, "ol": true, "li": true, "table": true,
	"tr": true, "blockquote": true, "pre": true, "hr": true, "center": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"dl": true, "dt": true, "dd": true, "address": true, "section": true,
}

// skipped elements contribute nothing (not even their text).
var skipped = map[string]bool{"script": true, "style": true, "head": true, "title": true}

// Parse converts Mumble HTML into blocks. Text without any markup keeps
// its line breaks (some clients send plain text). Faulty HTML is read as
// Tidy repairs it.
func Parse(s string) []Block {
	if !strings.Contains(s, "<") {
		return plainBlocks(html.UnescapeString(s))
	}

	p := &parser{rules: new(int), items: new(int)}
	s = Tidy(s)
	d := tidyDecoder(s)
	for {
		from := d.InputOffset()
		tok, err := d.Token()
		if tok == nil || err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.CharData:
			if p.skip == 0 {
				p.text(string(t))
			}
		case xml.StartElement:
			if p.skip == 0 && strings.EqualFold(t.Name.Local, "table") {
				p.newline()
				p.openLook(t)
				t := p.readTable(d)
				p.closeLook("table")
				t.html = s[from:d.InputOffset()]
				p.flush()
				p.addTable(t)
				continue
			}
			p.start(t)
		case xml.EndElement:
			p.end(t.Name.Local)
		}
	}
	p.flush()
	return p.blocks
}

// plainBlocks is a text without markup: one paragraph that keeps its
// line breaks, its addresses made links.
func plainBlocks(s string) []Block {
	p := &parser{pre: 1, bol: true}
	p.text(strings.TrimSpace(strings.Map(onlyLegal, s)))
	p.flush()
	return p.blocks
}

// open is an open Pango tag: its HTML element and the markup that opened it.
type open struct {
	element string
	tag     string // pango tag name
	start   string // full opening markup
}

type parser struct {
	blocks []Block
	b      strings.Builder
	stack  []open
	// styles are the looks of the open elements, base the one around them;
	// span is the tag that gives the text written last its look.
	styles []styled
	base   Look
	span   string
	skip   int  // depth inside skipped elements
	pre    int  // depth inside <pre>
	space  bool // a collapsed space is pending
	bol    bool // at the beginning of a line
	// broken: the text since the last block has a line break. At the
	// beginning of a line, right before a block or its end, it leaves an
	// empty line, as in clients built on Qt.
	broken bool
	// lists are the open lists, marker is that of an item nothing of which
	// was added yet, blank how many empty lines come before the next block.
	lists  []list
	marker string
	blank  int
	// link is the open link (href ""=none) and the text it shows so far;
	// links are the finished ones of the current paragraph.
	link     string
	linkText strings.Builder
	links    []Link
	// cells counts the cells of the tables so far, rules the separator lines
	// and items the list items of the whole message.
	cells        int
	rules, items *int
}

// text adds character data; addresses in it that are not inside a link
// already become links.
func (p *parser) text(s string) {
	if p.link != "" {
		p.linkText.WriteString(s)
		p.plainText(s)
		return
	}
	at := 0
	for _, r := range Addresses(s) {
		addr := s[r[0]:r[1]]
		p.plainText(s[at:r[0]])
		p.openLink("a", addr)
		p.linkText.WriteString(addr)
		p.plainText(addr)
		p.pop("a")
		at = r[1]
	}
	p.plainText(s[at:])
}

// openLink starts a link to href. It has no title: the label shows the
// target as its tooltip itself (paragraph).
func (p *parser) openLink(element, href string) {
	p.link = href
	p.linkText.Reset()
	p.push(element, "a", `<a href="`+html.EscapeString(href)+`">`)
}

func (p *parser) plainText(s string) {
	if p.pre > 0 {
		p.write(s)
		return
	}
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			p.space = true
			continue
		}
		p.write(string(r))
	}
}

func (p *parser) write(s string) {
	l := p.look()
	if p.link != "" {
		// Links have their own, also where a client wrote it out.
		l.Color, l.Underline = "", false
	}
	span := l.span()
	if span != p.span {
		p.endSpan()
	}
	if p.space && !p.bol && p.b.Len() > 0 {
		p.b.WriteByte(' ')
	}
	p.space = false
	if span != p.span {
		p.b.WriteString(span)
		p.span = span
	}
	p.b.WriteString(html.EscapeString(s))
	p.bol = strings.HasSuffix(s, "\n")
}

// endSpan ends the look of the text written last. It is the innermost tag:
// nothing else opens or closes inside it.
func (p *parser) endSpan() {
	if p.span != "" {
		p.b.WriteString("</span>")
		p.span = ""
	}
}

func (p *parser) newline() {
	p.endSpan()
	if p.link != "" {
		p.linkText.WriteString("\n")
	}
	if p.b.Len() > 0 && (!p.bol || p.broken) {
		p.b.WriteString("\n")
		p.bol = true
	}
	p.space, p.broken = false, false
}

func (p *parser) start(t xml.StartElement) {
	name := strings.ToLower(t.Name.Local)
	p.openLook(t)
	if skipped[name] {
		p.skip++
		return
	}
	if p.skip > 0 {
		return
	}
	if block[name] {
		p.newline()
	}
	switch name {
	case "br":
		p.endSpan()
		p.broken = p.broken || !p.bol && p.b.Len() > 0
		p.b.WriteString("\n")
		p.bol = true
		p.space = false
		return
	case "ul", "ol":
		p.startList(t, name)
	case "li":
		p.startItem(t)
	case "pre":
		p.pre++
	case "hr":
		if *p.rules < maxRules {
			*p.rules++
			p.flush()
			p.add(Block{Rule: true})
		}
	case "img":
		p.image(attr(t, "src"))
		return
	case "a":
		if href := strings.TrimSpace(attr(t, "href")); safeLink(href) && p.link == "" {
			p.openLink(name, href)
		}
		return
	}
	if tag, ok := inline[name]; ok {
		p.push(name, tag, "<"+tag+">")
	}
}

func (p *parser) end(element string) {
	name := strings.ToLower(element)
	p.closeLook(name)
	if skipped[name] {
		if p.skip > 0 {
			p.skip--
		}
		return
	}
	if p.skip > 0 {
		return
	}
	if name == "pre" && p.pre > 0 {
		p.pre--
	}
	p.pop(name)
	if block[name] && name != "hr" { // nothing is in an hr
		p.newline()
	}
	switch name {
	case "li":
		p.part()
		p.endItem()
	case "ul", "ol":
		p.endList()
	}
}

func (p *parser) push(element, tag, start string) {
	p.endSpan()
	// A space pending from the text before belongs in front of the tag.
	if p.space && !p.bol && p.b.Len() > 0 {
		p.b.WriteByte(' ')
	}
	p.space = false
	p.b.WriteString(start)
	p.stack = append(p.stack, open{element: element, tag: tag, start: start})
}

// pop closes the innermost open tag of element, closing and reopening the
// tags opened inside it so the markup stays well nested.
func (p *parser) pop(element string) {
	i := len(p.stack) - 1
	for i >= 0 && p.stack[i].element != element {
		i--
	}
	if i < 0 {
		return
	}
	p.endSpan()
	for j := len(p.stack) - 1; j >= i; j-- {
		p.b.WriteString("</" + p.stack[j].tag + ">")
		if p.stack[j].tag == "a" && p.link != "" {
			p.links = append(p.links, Link{Href: p.link, Text: strings.TrimSpace(p.linkText.String())})
			p.link = ""
		}
	}
	reopen := append([]open(nil), p.stack[i+1:]...)
	p.stack = p.stack[:i]
	for _, o := range reopen {
		p.b.WriteString(o.start)
		p.stack = append(p.stack, o)
	}
}

// flush ends the current paragraph (closing its open tags).
func (p *parser) flush() {
	p.endSpan()
	for _, v := range slices.Backward(p.stack) {
		p.b.WriteString("</" + v.tag + ">")
	}
	all := p.b.String()
	m := strings.TrimLeft(all, "\n ")
	before := strings.Count(all, "\n") - strings.Count(m, "\n")
	after := strings.Count(m, "\n")
	m = trimEnd(m)
	after -= strings.Count(m, "\n")
	if p.link != "" {
		// The link goes on in the next paragraph: what it showed so far
		// belongs to this one.
		p.links = append(p.links, Link{Href: p.link, Text: strings.TrimSpace(p.linkText.String())})
		p.linkText.Reset()
	}
	if visible(m) {
		p.blank += before
		p.add(Block{Markup: m, Links: p.links})
		p.blank = max(after-1, 0) // the first ends the line
	} else {
		p.blank += before + after
	}
	p.links = nil
	p.b.Reset()
	p.bol = true
	p.space, p.broken = false, false
	// Formatting continues in the next paragraph.
	for _, o := range p.stack {
		p.b.WriteString(o.start)
	}
}

// trimEnd drops line breaks and spaces at the end of markup, also those
// right before its last closing tags.
func trimEnd(markup string) string {
	markup = strings.TrimRight(markup, "\n ")
	text := markup
	for strings.HasSuffix(text, ">") {
		i := strings.LastIndexByte(text, '<')
		if !strings.HasPrefix(text[i:], "</") {
			break
		}
		text = text[:i]
	}
	return strings.TrimRight(text, "\n ") + markup[len(text):]
}

// image adds an image as its own block. A remote image is not fetched
// (that would tell its host who reads the message); its stand-in opens it
// in the browser.
func (p *parser) image(src string) {
	if src == "" {
		return
	}
	p.flush()
	if data, ok := decodeDataURI(src); ok {
		kind, _, _ := strings.Cut(strings.TrimSpace(src), ",")
		p.add(Block{Image: data, kind: kind})
		return
	}
	m := Missing(src, nil)
	p.add(Block{Missing: &m})
	if p.link != "" {
		p.text("[image]") // the link around it stays
	}
}

// decodeDataURI decodes a data: image URI, tolerating the variants found
// in the wild: any case, extra parameters before ";base64", URL-encoded
// or wrapped payloads, missing padding and URL-safe base64.
func decodeDataURI(src string) ([]byte, bool) {
	src = strings.TrimSpace(src)
	if len(src) < 11 || !strings.EqualFold(src[:11], "data:image/") {
		return nil, false
	}
	meta, payload, ok := strings.Cut(src[5:], ",")
	if !ok || !strings.Contains(strings.ToLower(meta), ";base64") {
		return nil, false
	}
	if strings.Contains(payload, "%") {
		if u, err := url.PathUnescape(payload); err == nil {
			payload = u
		}
	}
	payload = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, payload)
	if base64.StdEncoding.DecodedLen(len(payload)) > maxImageBytes {
		return nil, false
	}
	trimmed := strings.TrimRight(payload, "=")
	for _, dec := range []func(string) ([]byte, error){
		base64.StdEncoding.DecodeString,
		func(s string) ([]byte, error) { return base64.RawStdEncoding.DecodeString(trimmed) },
		func(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(trimmed) },
	} {
		if data, err := dec(payload); err == nil && len(data) > 0 {
			return data, true
		}
	}
	return nil, false
}

// safeLink allows only schemes a click may open (see schemes).
func safeLink(href string) bool { return kindOf(href) != linkNever }

func attr(t xml.StartElement, name string) string {
	for _, a := range t.Attr {
		if strings.EqualFold(a.Name.Local, name) {
			return a.Value
		}
	}
	return ""
}

// visible reports whether markup holds text other than spaces and line breaks.
func visible(markup string) bool {
	return strings.ContainsFunc(PlainText(markup), func(r rune) bool { return r != ' ' && r != '\n' })
}

// DecodeDataURI decodes a data: image URI (see decodeDataURI).
func DecodeDataURI(src string) ([]byte, bool) { return decodeDataURI(src) }

// SafeLink reports whether a link may be opened by a click.
func SafeLink(href string) bool { return safeLink(href) }
