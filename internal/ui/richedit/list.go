package richedit

import (
	"encoding/xml"
	"html"
	"slices"
	"strconv"
	"strings"

	"github.com/one337/murmel/internal/ui/richtext"
)

// Item is what a list item has besides its text.
type Item struct {
	// Depth is how many lists the item's list is in.
	Depth int
	// Mark is what stands before the item: "" for the usual bullet of that
	// depth, else the name of a bullet (disc, circle, square), of a kind of
	// number (decimal, lower-alpha, …) or "none".
	Mark string
	// Restart: a list begins with this item where it would else go on, or
	// not with 1. Number is its number.
	Restart bool
	Number  int
}

// Numbered reports whether the item has a number.
func (i Item) Numbered() bool { return i.Mark == "decimal" || strings.Contains(i.Mark, "-") }

// Marker is what stands before the item if it is the nth of its list.
func (i Item) Marker(n int) string {
	switch i.Mark {
	case "":
		return richtext.Marker(richtext.BulletKind(i.Depth+1), n)
	case "none":
		return ""
	}
	return richtext.Marker(i.Mark, n)
}

// maxItemDepth is the deepest that a list of the editor is in others.
const maxItemDepth = 20

// listInfo is what the items of a list read from HTML have in common.
type listInfo struct {
	level       int // 1 for one that is in no other
	kind        string
	start, next int
}

func readList(t xml.StartElement, outer int) listInfo {
	l := listInfo{level: richtext.ListLevel(t, outer), kind: "decimal", start: richtext.ListNumber(t, "start", 1)}
	if strings.EqualFold(t.Name.Local, "ul") {
		l.kind = richtext.BulletKind(l.level)
	}
	l.kind = richtext.ListKind(t, l.kind)
	l.next = l.start
	return l
}

// item is an item of l with markers of that kind.
func (l listInfo) item(kind string) Item {
	i := Item{Depth: min(l.level-1, maxItemDepth), Mark: kind}
	switch kind {
	case richtext.BulletKind(l.level):
		i.Mark = ""
	case "":
		i.Mark = "none"
	}
	return i
}

// startItem reads the start of an item. Its number stays in Number until
// all lines are read (numberItems).
func (p *parser) startItem(t xml.StartElement) Item {
	if len(p.lists) == 0 { // outside of a list
		return listInfo{level: 1}.item(richtext.BulletKind(1))
	}
	l := &p.lists[len(p.lists)-1]
	i := l.item(richtext.ListKind(t, l.kind))
	i.Number = richtext.ListNumber(t, "value", l.next)
	l.next = i.Number + 1
	return i
}

// numberItems notes where the numbers read are not those the items have by
// their order.
func numberItems(lines []Line) {
	var c counter
	for i := range lines {
		l := &lines[i]
		n := l.Number
		l.Number = 0
		if got := c.number(*l); l.Kind == ItemLine && l.Numbered() && got != n {
			l.Restart, l.Number = true, n
			c.number(*l)
		}
	}
}

// counter numbers the items of the lists in consecutive lines.
type counter struct{ open []counted }

// counted is an open list: what its items look like and its next number.
type counted struct {
	mark string
	next int
}

// number is the number of the line after those before, 0 if it is no item.
func (c *counter) number(l Line) int {
	if l.Kind != ItemLine {
		c.open = c.open[:0]
		return 0
	}
	if len(c.open) > l.Depth+1 {
		c.open = c.open[:l.Depth+1]
	}
	if n := len(c.open); n == l.Depth+1 && (l.Restart || c.open[n-1].mark != l.Mark) {
		c.open = c.open[:n-1]
	}
	for len(c.open) < l.Depth+1 {
		c.open = append(c.open, counted{l.Mark, 1})
	}
	top := &c.open[l.Depth]
	if l.Restart {
		top.next = l.Number
	}
	top.next++
	return top.next - 1
}

// listWriter writes items as HTML, one list for those that follow each
// other, with the lists inside an item in that item.
type listWriter struct {
	b    *strings.Builder
	open []openList
	// outer is how many of these lists were open before.
	outer int
}

type openList struct {
	name, mark string
	item       bool // an item of it is open
}

// write writes the item l with its attributes and content.
func (w *listWriter) write(l Line, attrs, content string) {
	w.close(l.Depth + 1)
	if n := len(w.open); n == l.Depth+1 && n > w.outer && (l.Restart || w.open[n-1].mark != l.Mark) {
		w.close(n - 1)
	}
	for len(w.open) < l.Depth+1 {
		name, kind := l.tag(len(w.open) == l.Depth)
		w.b.WriteString("<" + name + kind + ">")
		w.open = append(w.open, openList{name: name, mark: l.Mark})
	}
	w.endItem()
	w.b.WriteString("<li" + attrs + ">" + content)
	w.open[l.Depth].item = true
}

// tag is the element of the item's list and its attributes; last tells that
// the list is the item's own, not one around that.
func (i Item) tag(last bool) (name, attrs string) {
	name = "ul"
	if i.Numbered() {
		name = "ol"
	}
	if !last {
		return name, ""
	}
	switch i.Mark {
	case "", "decimal":
	case "none":
		attrs = ` style="list-style-type:none"`
	case "lower-alpha":
		attrs = ` type="a"`
	case "upper-alpha":
		attrs = ` type="A"`
	case "lower-roman":
		attrs = ` type="i"`
	case "upper-roman":
		attrs = ` type="I"`
	default:
		attrs = ` type="` + html.EscapeString(i.Mark) + `"`
	}
	if i.Restart && i.Number != 1 {
		attrs += ` start="` + strconv.Itoa(i.Number) + `"`
	}
	return name, attrs
}

func (w *listWriter) endItem() {
	if n := len(w.open); n > 0 && w.open[n-1].item {
		w.b.WriteString("</li>")
		w.open[n-1].item = false
	}
}

// close closes lists until n are open.
func (w *listWriter) close(n int) {
	for len(w.open) > max(n, w.outer) {
		w.endItem()
		w.b.WriteString("</" + w.open[len(w.open)-1].name + ">")
		w.open = w.open[:len(w.open)-1]
	}
}

// finish ends the lists it has begun.
func (w *listWriter) finish() {
	if w.b == nil {
		return
	}
	w.close(0)
	w.endItem()
	w.open, w.outer = nil, 0
}

// ListsHTML writes the items that lines starts with, and tells how many
// these are. content writes the text of one.
func ListsHTML(lines []Line, content func([]Run) string) (string, int) {
	n := slices.IndexFunc(lines, func(l Line) bool { return l.Kind != ItemLine })
	if n < 0 {
		n = len(lines)
	}
	var b strings.Builder
	w := listWriter{b: &b}
	for _, l := range lines[:n] {
		w.write(l, "", content(l.Runs))
	}
	w.finish()
	return b.String(), n
}

// Markers are what stands before the lines, "" for those that are no items.
func Markers(lines []Line) []string {
	var c counter
	out := make([]string, len(lines))
	for i, l := range lines {
		if n := c.number(l); l.Kind == ItemLine {
			out[i] = l.Marker(n)
		}
	}
	return out
}
