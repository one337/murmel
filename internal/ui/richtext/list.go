package richtext

import (
	"encoding/xml"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// maxItems is how many list items of a message stand in a row of their own;
// further ones are lines of one text.
const maxItems = 500

// Lists are indented this far per level (px), and no further than so many.
const (
	ListIndent    = 20
	MaxListIndent = 6
)

// List is what the items of a list have in common.
type List struct {
	Level int // 1 for one that is in no other
	Chars int // the length of the longest marker
}

// list is an open list, or one whose items are lines of the text around
// (flat).
type list struct {
	of   *List
	kind string // decimal, lower-alpha, …; "" for no markers
	next int
	flat bool
}

// listKinds are the markers that the type of a list means.
var listKinds = map[string]string{
	"1": "decimal", "a": "lower-alpha", "A": "upper-alpha", "i": "lower-roman", "I": "upper-roman",
	"disc": "disc", "circle": "circle", "square": "square", "none": "",
}

// ListKind is the marker that the attributes of a list or an item ask for,
// else the one it has: decimal, lower-alpha, …, disc, circle or square; "" for
// no markers.
func ListKind(t xml.StartElement, kind string) string {
	asked := strings.TrimSpace(attr(t, "type"))
	if len(asked) > 1 {
		asked = strings.ToLower(asked)
	}
	if k, ok := listKinds[asked]; ok {
		kind = k
	}
	for name, value := range Declarations(attr(t, "style")) {
		if name != "list-style-type" && name != "list-style" {
			continue
		}
		for word := range strings.FieldsSeq(strings.ToLower(value)) {
			switch word {
			case "none":
				kind = ""
			case "lower-latin", "upper-latin":
				kind = word[:6] + "alpha"
			case "decimal", "lower-alpha", "upper-alpha", "lower-roman", "upper-roman", "disc", "circle", "square":
				kind = word
			}
		}
	}
	return kind
}

// Marker is what stands before the item with the number n.
func Marker(kind string, n int) string {
	switch kind {
	case "":
		return ""
	case "disc":
		return "•"
	case "circle":
		return "◦"
	case "square":
		return "▪"
	}
	number := strconv.Itoa(n)
	if lower, format, _ := strings.Cut(kind, "-"); n > 0 && format != "" {
		s := number
		switch {
		case format == "alpha":
			s = alpha(n)
		case n < 4000:
			s = roman(n)
		}
		if number = s; lower == "upper" {
			number = strings.ToUpper(s)
		}
	}
	return number + "."
}

// alpha counts a, b, … z, aa, ab, …
func alpha(n int) string {
	s := ""
	for ; n > 0; n = (n - 1) / 26 {
		s = string(rune('a'+(n-1)%26)) + s
	}
	return s
}

func roman(n int) string {
	var b strings.Builder
	for _, r := range []struct {
		value  int
		letter string
	}{
		{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"},
		{10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"},
	} {
		for ; n >= r.value; n -= r.value {
			b.WriteString(r.letter)
		}
	}
	return b.String()
}

// ListNumber reads a number of a list, def if there is none. It is bounded, so
// that counting on from it never overflows.
func ListNumber(t xml.StartElement, name string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(attr(t, name)))
	if err != nil {
		return def
	}
	const most = 1_000_000_000
	return min(max(n, -most), most)
}

// list is the innermost open list, nil outside of any.
func (p *parser) list() *list {
	if len(p.lists) == 0 {
		return nil
	}
	return &p.lists[len(p.lists)-1]
}

// part ends the paragraph at the start or end of a list or an item. Where
// items are lines of the text around it does nothing.
func (p *parser) part() {
	l := p.list()
	if l != nil && l.flat || l == nil && *p.items >= maxItems {
		return
	}
	p.flush()
}

// ListLevel is the level of the list t inside one of the level outer (0:
// none). Clients built on Qt also write lists that belong into others after
// them, with the level.
func ListLevel(t xml.StartElement, outer int) int {
	level := outer + 1
	for name, value := range Declarations(attr(t, "style")) {
		if n, err := strconv.Atoi(value); err == nil && name == "-qt-list-indent" {
			level = min(max(level, n), 100)
		}
	}
	return level
}

// BulletKind is the bullet of a list of that level that asks for none.
func BulletKind(level int) string {
	return []string{"disc", "circle", "square"}[min(level, 3)-1]
}

func (p *parser) startList(t xml.StartElement, name string) {
	p.part()
	p.endItem()
	outer := 0
	if o := p.list(); o != nil {
		outer = o.of.Level
	}
	l := list{of: &List{Level: ListLevel(t, outer)}, kind: "decimal", next: ListNumber(t, "start", 1)}
	if name == "ul" {
		l.kind = BulletKind(l.of.Level)
	}
	l.kind = ListKind(t, l.kind)
	l.flat = *p.items >= maxItems
	p.lists = append(p.lists, l)
}

func (p *parser) endList() {
	if len(p.lists) == 0 {
		return
	}
	p.part()
	p.lists = p.lists[:len(p.lists)-1]
}

func (p *parser) startItem(t xml.StartElement) {
	if len(p.lists) == 0 { // outside of a list, as browsers show it
		p.startList(xml.StartElement{}, "ul")
		p.lists[0].next = 0
	}
	p.part()
	l := p.list()
	*p.items++
	l.flat = l.flat || *p.items > maxItems
	n := ListNumber(t, "value", l.next)
	l.next = n + 1
	m := Marker(ListKind(t, l.kind), n)
	if l.flat {
		p.b.WriteString(strings.Repeat("\u2003", min(l.of.Level, MaxListIndent)-1))
		if m != "" {
			p.b.WriteString(m + " ")
		}
		p.bol = false
		return
	}
	l.of.Chars = max(l.of.Chars, utf8.RuneCountInString(m))
	p.marker = m
}

// endItem ends an item or what of it stands before a list in it; one without
// anything in it is an empty line.
func (p *parser) endItem() {
	if p.marker != "" {
		p.add(Block{})
	}
}

// add adds blocks, as part of the item they are in. blank is how many empty
// lines stand before them: beside a list the paragraph before gets them.
func (p *parser) add(blocks ...Block) {
	for _, b := range blocks {
		if l := p.list(); l != nil && !l.flat && b.List == nil {
			b.List, b.Marker = l.of, p.marker
			p.marker = ""
		}
		if n := len(p.blocks); n > 0 && p.blank > 0 && p.blocks[n-1].text() && (b.List != nil || p.blocks[n-1].List != nil) {
			p.blocks[n-1].Markup += strings.Repeat("\n", p.blank)
		}
		p.blank = 0
		p.blocks = append(p.blocks, b)
	}
}

// text reports whether b is a paragraph.
func (b Block) text() bool { return b.Image == nil && b.Missing == nil && b.Table == nil && !b.Rule }

// item is the row of a list item, or of what else stands in it: the marker
// (none after the first), and content beside it, whose lines all start at the
// same place.
func item(block Block, content gtk.Widgetter) *gtk.Box {
	row := gtk.NewBox(gtk.OrientationHorizontal, 6)
	row.AddCSSClass("rich-item")
	row.SetMarginStart(ListIndent * (min(block.List.Level, MaxListIndent) - 1))
	m := gtk.NewLabel(block.Marker)
	m.SetXAlign(1)
	m.SetWidthChars(max(block.List.Chars, 2))
	if block.text() {
		m.SetVAlign(gtk.AlignBaselineFill)
		gtk.BaseWidget(content).SetVAlign(gtk.AlignBaselineFill)
	} else {
		m.SetVAlign(gtk.AlignStart)
	}
	row.Append(m)
	row.Append(content)
	return row
}
