package richedit

import (
	"encoding/xml"
	"slices"
	"strconv"
	"strings"

	"github.com/one337/murmel/internal/ui/richtext"
)

// Loss is a kind of formatting that the editor does not know: Parse leaves
// it out, so a paragraph loses it when it is edited.
type Loss uint8

// The kinds, in the order Losses lists them.
const (
	LostUnderline Loss = iota
	LostStrikethrough
	LostEmphasis // bold and italic written as a style: Parse only knows the elements
	LostColors
	LostSizes
	LostFonts
	LostAlignment
	LostIndents
	LostScripts // superscript and subscript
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
// Clients built on Qt add formatting that nobody chose: colour and
// underline of links, bold and larger text in headings, margins, and a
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
	var heading, link bool
	lists := 0
	for _, e := range open {
		if e.name == "ul" || e.name == "ol" {
			lists++
		}
		switch e.name {
		case "h1", "h2", "h3", "h4", "h5", "h6":
			heading = true
		case "a":
			link = link || e.href != ""
		}
	}
	for _, e := range open {
		if e.stays {
			continue
		}
		switch e.name {
		case "html", "body":
			continue // the default font of a whole document
		case "u", "ins":
			mark(found, LostUnderline, !link)
		case "s", "strike", "del":
			found[LostStrikethrough] = true
		case "big", "small":
			found[LostSizes] = true
		case "font":
			mark(found, LostColors, e.attrs["color"] != "" && !link)
			mark(found, LostSizes, e.attrs["size"] != "")
			mark(found, LostFonts, e.attrs["face"] != "")
		case "code", "tt", "kbd", "samp", "pre":
			found[LostFonts] = true
		case "sub", "sup":
			found[LostScripts] = true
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
		countStyle(e, heading, link, found)
	}
}

// countStyle marks what the editor drops of an element's style and
// alignment.
func countStyle(e openElement, heading, link bool, found *[lossKinds]bool) {
	st := e.style
	line := st["text-decoration"] + " " + st["text-decoration-line"]
	mark(found, LostUnderline, strings.Contains(line, "underline") && !link)
	mark(found, LostStrikethrough, strings.Contains(line, "line-through"))
	weight, _ := strconv.Atoi(st["font-weight"])
	mark(found, LostEmphasis, (weight >= 600 || strings.HasPrefix(st["font-weight"], "bold")) && !heading)
	mark(found, LostEmphasis, st["font-style"] == "italic" || st["font-style"] == "oblique")
	mark(found, LostColors, st["color"] != "" && !link)
	for _, k := range []string{"background-color", "background"} {
		mark(found, LostColors, st[k] != "" && st[k] != "transparent" && st[k] != "none")
	}
	// Qt writes a heading's size as a word ("x-large"); a size with a unit
	// was chosen.
	size := st["font-size"]
	mark(found, LostSizes, size != "" && (!heading || strings.ContainsAny(size, "0123456789")))
	mark(found, LostFonts, st["font-family"] != "")
	mark(found, LostScripts, st["vertical-align"] == "sub" || st["vertical-align"] == "super")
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
