package richedit

import (
	"encoding/xml"
	"slices"
	"strings"

	"github.com/one337/murmel/internal/ui/richtext"
)

// Loss is a kind of formatting that the editor does not know: Parse leaves
// it out, so a paragraph loses it when it is edited.
type Loss uint8

// The kinds, in the order Losses lists them.
const (
	LostBackgrounds Loss = iota // the colour behind text
	LostFonts                   // but not whether all letters have the same width
	LostAlignment
	LostIndents
	LostNumbering
	LostNestedLists
	LostTables
	LostSeparators
	LostLinks // on an image, or to an address Murmel does not open
	lossKinds
)

// Losses lists the formatting in the description s that a paragraph with it
// loses when it is edited. What holds the paragraphs stays: lists with
// their numbers, a centred part, an indented one.
//
// Clients built on Qt add formatting that nobody chose: margins, and a
// default font on the whole document. That does not count. Formatting
// without text in it does not count either.
func Losses(s string) []Loss {
	if !strings.Contains(s, "<") {
		return nil
	}
	stays := readSource(s) != nil
	s, cells := withoutFixed(richtext.Tidy(s))
	var (
		found [lossKinds]bool
		open  []openElement
	)
	for _, c := range cells {
		for _, l := range Losses(c) {
			found[l] = true
		}
	}
	d := xml.NewDecoder(strings.NewReader(s))
	d.CharsetReader = richtext.SameCharset
	for {
		tok, err := d.Token()
		if tok == nil || err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			e := readElement(t)
			e.stays = stays && wrappers[e.name] && (len(open) == 0 || open[len(open)-1].stays)
			switch e.name {
			case "hr":
				found[LostSeparators] = true
			case "img":
				if slices.ContainsFunc(open, func(o openElement) bool { return o.href != "" }) {
					found[LostLinks] = true
				}
			}
			open = append(open, e)
		case xml.EndElement:
			if len(open) > 0 {
				open = open[:len(open)-1]
			}
		case xml.CharData:
			if strings.TrimSpace(string(t)) != "" {
				countLosses(open, &found)
			}
		}
	}
	var out []Loss
	for l, lost := range found {
		if lost {
			out = append(out, Loss(l))
		}
	}
	return out
}

// withoutFixed is the well-formed html without its tables and separator
// lines, and the cells of the tables: a cell is edited like a text of its
// own. What cannot be edited loses nothing.
func withoutFixed(html string) (rest string, cells []string) {
	p := parse(html)
	var b strings.Builder
	at := 0
	for i, l := range p.lines {
		if l.Kind == FixedLine {
			b.WriteString(html[at:p.spans[i].from])
			at = p.spans[i].to
			if t := readTable(l.Raw); t != nil {
				for i := range t.cells {
					cells = append(cells, t.cell(i))
				}
			}
		}
	}
	return b.String() + html[at:], cells
}

// openElement is an element around the text being read.
type openElement struct {
	name  string
	href  string            // of a link
	attrs map[string]string // names and values in lower case
	style map[string]string // the declarations of its style attribute, likewise
	// stays: the element holds paragraphs and stays around an edited one.
	stays bool
}

func readElement(t xml.StartElement) openElement {
	e := openElement{name: strings.ToLower(t.Name.Local), attrs: map[string]string{}, style: map[string]string{}}
	for _, a := range t.Attr {
		name := strings.ToLower(a.Name.Local)
		e.attrs[name] = strings.ToLower(strings.TrimSpace(a.Value))
		if e.name == "a" && name == "href" {
			e.href = strings.TrimSpace(a.Value)
		}
	}
	for decl := range strings.SplitSeq(e.attrs["style"], ";") {
		if k, v, ok := strings.Cut(decl, ":"); ok {
			e.style[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return e
}

// countLosses marks in found what the editor drops around a text inside
// the elements open.
func countLosses(open []openElement, found *[lossKinds]bool) {
	lists := 0
	for _, e := range open {
		if e.name == "ul" || e.name == "ol" {
			lists++
		}
	}
	for _, e := range open {
		if e.stays {
			continue
		}
		switch e.name {
		case "html", "body":
			continue // the default font of a whole document
		case "font":
			mark(found, LostFonts, e.attrs["face"] != "" && !richtext.IsMono(e.attrs["face"]))
		case "pre":
			found[LostFonts] = true
		case "center":
			found[LostAlignment] = true
		case "blockquote":
			found[LostIndents] = true
		case "table":
			found[LostTables] = true
		case "ol":
			found[LostNumbering] = true
			mark(found, LostNestedLists, lists > 1)
		case "ul":
			mark(found, LostNestedLists, lists > 1)
		case "a":
			mark(found, LostLinks, e.href != "" && !richtext.SafeLink(e.href))
		}
		countStyle(e, found)
	}
}

// countStyle marks what the editor drops of an element's style and
// alignment.
func countStyle(e openElement, found *[lossKinds]bool) {
	st := e.style
	for _, k := range []string{"background-color", "background"} {
		mark(found, LostBackgrounds, st[k] != "" && st[k] != "transparent" && st[k] != "none")
	}
	mark(found, LostFonts, st["font-family"] != "" && !richtext.IsMono(st["font-family"]))
	for _, align := range []string{e.attrs["align"], st["text-align"]} {
		mark(found, LostAlignment, align == "center" || align == "right" || align == "justify")
	}
	for _, k := range []string{"margin-left", "text-indent", "-qt-block-indent"} {
		mark(found, LostIndents, strings.Trim(st[k], "0.pxtem%") != "" && e.name != "ul" && e.name != "ol")
	}
}

func mark(found *[lossKinds]bool, l Loss, lost bool) {
	if lost {
		found[l] = true
	}
}
