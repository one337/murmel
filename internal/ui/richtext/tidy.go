package richtext

import (
	"encoding/xml"
	"html"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Tidy returns s as well-formed XML. A well-formed s comes back as it is;
// in any other only the faulty places change: tags left open are closed,
// stray ones go, attributes get their quotes and characters that need it
// are escaped. Nothing of the text is lost, also behind a fault that ends
// what xml.Decoder reads. As s may come from anyone, the time this takes
// grows with its length only, whatever the faults.
func Tidy(s string) string {
	if WellFormed(s) {
		return s
	}
	t := &tidier{src: s}
	for t.pos < len(s) {
		t.next()
	}
	for len(t.open) > 0 {
		t.closeTop()
	}
	return t.out.String()
}

// WellFormed reports whether s is well-formed inside an element.
func WellFormed(s string) bool {
	d := xml.NewDecoder(strings.NewReader("<d>" + s + "</d>"))
	d.CharsetReader = SameCharset
	depth := 0
	for {
		tok, err := d.Token()
		if err != nil {
			return err == io.EOF
		}
		switch tok.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			// s must not close the element around it.
			if depth--; depth == 0 && d.InputOffset() != int64(len(s)+len("<d></d>")) {
				return false
			}
		}
	}
}

// SameCharset: what is read is a string in UTF-8, whatever it says.
func SameCharset(_ string, r io.Reader) (io.Reader, error) { return r, nil }

// decoder reads the HTML s to its end, repaired where it is faulty.
func decoder(s string) *xml.Decoder { return tidyDecoder(Tidy(s)) }

// tidyDecoder reads s, which Tidy has repaired.
func tidyDecoder(s string) *xml.Decoder {
	d := xml.NewDecoder(strings.NewReader(s))
	d.CharsetReader = SameCharset
	return d
}

type tidier struct {
	src  string
	pos  int
	out  strings.Builder
	open []string // the names of the open elements as written
	// simple: a declaration or instruction had no end the decoder knows; it
	// is not asked again. noEnd are the endings known not to follow.
	simple bool
	noEnd  map[string]bool
}

// maxOpen is how many elements may be open inside each other when faulty
// HTML is repaired. The tags of deeper ones go, their text stays.
const maxOpen = 256

// voidElements have no content and no end tag in HTML.
var voidElements = map[string]bool{
	"area": true, "base": true, "basefont": true, "br": true, "col": true, "frame": true, "hr": true,
	"img": true, "input": true, "isindex": true, "link": true, "meta": true, "param": true,
}

var (
	faultyStart = regexp.MustCompile(`^<([A-Za-z][A-Za-z0-9]*)((?:[^<>"']|"[^"]*"|'[^']*')*)>`)
	faultyEnd   = regexp.MustCompile(`^</([A-Za-z][A-Za-z0-9]*)[^<>]*>`)
	attribute   = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_-]*)(?:\s*=\s*("[^"]*"|'[^']*'|[^\s"'>]+))?`)
)

// next reads one token at pos and writes it.
func (t *tidier) next() {
	rest := t.src[t.pos:]
	if strings.HasPrefix(rest, "<!--") {
		if n := t.upTo(rest, "-->"); n == 0 {
			t.asText(rest)
		} else {
			t.pos += n
			t.keep(rest[:n])
		}
		return
	}
	declaration := strings.HasPrefix(rest, "<!") || strings.HasPrefix(rest, "<?")
	if declaration && t.simple {
		t.faulty(rest)
		return
	}
	d := xml.NewDecoder(strings.NewReader(rest))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = SameCharset
	tok, err := d.RawToken()
	n := int(d.InputOffset())
	if err != nil {
		t.simple = t.simple || declaration
		t.faulty(rest)
		return
	}
	raw := rest[:n]
	t.pos += n
	switch tok := tok.(type) {
	case xml.StartElement:
		t.start(tok, raw)
	case xml.EndElement:
		t.end(name(tok.Name))
	case xml.CharData:
		// Text may be parted by something that went: no "]]>" may come of it.
		if WellFormed(raw) && raw[0] != ']' && raw[0] != '>' {
			t.out.WriteString(raw)
		} else {
			t.text(string(tok))
		}
	default: // declarations and instructions
		t.keep(raw)
	}
}

// keep writes raw, a comment or the like, unless something is wrong in it.
func (t *tidier) keep(raw string) {
	if WellFormed(raw) {
		t.out.WriteString(raw)
	}
}

// upTo is the length of rest up to and with end, 0 if there is none.
func (t *tidier) upTo(rest, end string) int {
	if t.noEnd[end] {
		return 0
	}
	if i := strings.Index(rest, end); i >= 0 {
		return i + len(end)
	}
	if t.noEnd == nil {
		t.noEnd = map[string]bool{}
	}
	t.noEnd[end] = true
	return 0
}

// faulty reads what the decoder does not.
func (t *tidier) faulty(rest string) {
	if m := faultyEnd.FindStringSubmatch(rest); m != nil {
		t.pos += len(m[0])
		t.end(m[1])
		return
	}
	if m := faultyStart.FindStringSubmatch(rest); m != nil {
		t.pos += len(m[0])
		tok := xml.StartElement{Name: xml.Name{Local: m[1]}}
		for _, a := range attribute.FindAllStringSubmatch(m[2], -1) {
			tok.Attr = append(tok.Attr, xml.Attr{Name: xml.Name{Local: a[1]}, Value: html.UnescapeString(strings.Trim(a[2], `"'`))})
		}
		t.start(tok, m[0])
		return
	}
	if strings.HasPrefix(rest, "<!") || strings.HasPrefix(rest, "<?") {
		if n := t.upTo(rest, ">"); n > 0 {
			t.pos += n
			return
		}
	}
	t.asText(rest)
}

// asText reads rest as text up to the next tag; a "<" that starts none is
// part of it.
func (t *tidier) asText(rest string) {
	n := strings.IndexByte(rest[1:], '<') + 1
	if n == 0 {
		n = len(rest)
	}
	t.pos += n
	t.text(html.UnescapeString(rest[:n]))
}

// name is an element's or attribute's name as written.
func name(n xml.Name) string {
	if n.Space != "" {
		return n.Space + ":" + n.Local
	}
	return n.Local
}

func (t *tidier) text(s string) {
	t.out.WriteString(html.EscapeString(strings.Map(onlyLegal, s)))
}

// onlyLegal is for strings.Map: it drops what XML does not allow.
func onlyLegal(r rune) rune {
	if legal(r) {
		return r
	}
	return -1
}

// legal reports whether XML allows the character.
func legal(r rune) bool {
	return r == '\t' || r == '\n' || r == '\r' || r >= 0x20 && r <= 0xD7FF ||
		r >= 0xE000 && r <= 0xFFFD && r != utf8.RuneError || r >= 0x10000
}

// start writes a start tag, raw as it was when nothing is wrong with it.
func (t *tidier) start(tok xml.StartElement, raw string) {
	n := name(tok.Name)
	if strings.Contains(n, ":") {
		return // from an office program; its prefix is declared nowhere
	}
	t.closeImplied(strings.ToLower(n))
	void := voidElements[strings.ToLower(n)]
	closed := strings.HasSuffix(raw, "/>")
	if !closed && !void && len(t.open) >= maxOpen {
		return
	}
	switch {
	case closed && WellFormed(raw), !closed && !void && WellFormed(raw+"</"+n+">"):
		t.out.WriteString(raw)
	default:
		t.out.WriteString("<" + n)
		seen := map[string]bool{}
		for _, a := range tok.Attr {
			an := name(a.Name)
			if seen[an] || strings.Contains(an, ":") {
				continue
			}
			seen[an] = true
			t.out.WriteString(" " + an + `="`)
			t.text(a.Value)
			t.out.WriteString(`"`)
		}
		if closed || void {
			t.out.WriteString("/")
		}
		t.out.WriteString(">")
	}
	if !closed && !void {
		t.open = append(t.open, n)
	}
}

// impliedEnd names the elements that end where the next of their kind
// starts, and the elements that keep them from it.
var impliedEnd = map[string]struct{ ends, within string }{
	"p":  {" p ", " table ul ol li div blockquote center "},
	"li": {" li ", " ul ol "},
	"td": {" td th ", " table "},
	"th": {" td th ", " table "},
	"tr": {" tr ", " table "},
}

// closeImplied closes what the start of the element named n ends.
func (t *tidier) closeImplied(n string) {
	rule, ok := impliedEnd[n]
	if !ok {
		return
	}
	for i := len(t.open) - 1; i >= 0; i-- {
		o := " " + strings.ToLower(t.open[i]) + " "
		if strings.Contains(rule.within, o) {
			return
		}
		if strings.Contains(rule.ends, o) {
			for len(t.open) > i {
				t.closeTop()
			}
			return
		}
	}
}

// end closes the innermost element named n and all inside it; without one
// the tag goes.
func (t *tidier) end(n string) {
	for i := len(t.open) - 1; i >= 0; i-- {
		if strings.EqualFold(t.open[i], n) {
			for len(t.open) > i {
				t.closeTop()
			}
			return
		}
	}
}

func (t *tidier) closeTop() {
	last := len(t.open) - 1
	t.out.WriteString("</" + t.open[last] + ">")
	t.open = t.open[:last]
}
