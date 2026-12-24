package richedit

import (
	"encoding/xml"
	"html"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

// tidy returns s as well-formed XML. A well-formed s comes back as it is;
// in any other only the faulty places change: tags left open are closed,
// stray ones go, attributes get their quotes and characters that need it
// are escaped. Nothing of the text is lost, also behind a fault that ends
// what xml.Decoder reads.
func tidy(s string) string {
	if wellFormed(s) {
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

// wellFormed reports whether s is well-formed inside an element.
func wellFormed(s string) bool {
	d := xml.NewDecoder(strings.NewReader("<d>" + s + "</d>"))
	d.CharsetReader = sameCharset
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

// sameCharset: what is read is a string in UTF-8, whatever it says.
func sameCharset(_ string, r io.Reader) (io.Reader, error) { return r, nil }

type tidier struct {
	src  string
	pos  int
	out  strings.Builder
	open []string // the names of the open elements as written
}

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
	d := xml.NewDecoder(strings.NewReader(rest))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = sameCharset
	tok, err := d.RawToken()
	n := int(d.InputOffset())
	if err != nil {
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
		if wellFormed(raw) {
			t.out.WriteString(raw)
		} else {
			t.text(string(tok))
		}
	default: // comments and the like
		if wellFormed(raw) {
			t.out.WriteString(raw)
		}
	}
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
	if strings.HasPrefix(rest, "<!--") || strings.HasPrefix(rest, "<!") || strings.HasPrefix(rest, "<?") {
		end := ">"
		if strings.HasPrefix(rest, "<!--") {
			end = "-->"
		}
		if i := strings.Index(rest, end); i >= 0 {
			t.pos += i + len(end)
			return
		}
	}
	// Text, up to the next tag; a "<" that starts none is part of it.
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
	t.out.WriteString(html.EscapeString(strings.Map(func(r rune) rune {
		if legal(r) {
			return r
		}
		return -1
	}, s)))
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
	switch {
	case closed && wellFormed(raw), !closed && !void && wellFormed(raw+"</"+n+">"):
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
