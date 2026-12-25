package richtext

import (
	"encoding/xml"
	"fmt"
	"math"
	"strconv"
	"strings"

	"golang.org/x/image/colornames"
)

// Look is the formatting of text that a style can give it.
type Look struct {
	Color string // #rrggbb as sent, "" for the usual one
	// Size is a font size of CSS that depends on nothing around it, as sent
	// where it was one ("18pt", "x-large"); "" for the usual one.
	Size string

	Bold, Italic, Underline, Strike, Mono bool
	// Script is "sub", "super" or "".
	Script string
}

// Text is shown between these sizes, whatever was sent: small text can be
// read, and large text leaves room for others.
const (
	minSize = 0.8
	maxSize = 1.5
)

// sizes are the words of CSS for font sizes, as large as Qt shows them: h6 to
// h1 are x-small to xx-large, the sizes 1 to 7 of the font element x-small to
// xxx-large, "big" and "small" are the next one.
var sizes = [...]struct {
	word string
	of   float64 // the usual size
}{{"xx-small", 0.7}, {"x-small", 0.7}, {"small", 0.8}, {"medium", 1}, {"large", 1.2}, {"x-large", 1.5}, {"xx-large", 2}, {"xxx-large", 2.4}}

const mediumSize = 3 // the usual one

// usualPoints is the text size that lengths are measured against: what
// clients built on Qt have by default on most desktops.
const usualPoints = 10

// HeadingSize is how large a heading of the level 1 to 6 is shown.
func HeadingSize(level int) float64 { return shownSize(headingWord(level)) }

func headingWord(level int) string { return sizes[7-level].word }

// ShownSize is how large text of a size in CSS is shown, in relation to the
// usual one.
func (l Look) ShownSize() float64 { return shownSize(l.Size) }

func shownSize(size string) float64 { return min(max(sizeOf(size), minSize), maxSize) }

// sizeOf is a size in CSS in relation to the usual one, 1 for one it does not
// know.
func sizeOf(size string) float64 {
	for _, s := range sizes {
		if s.word == size {
			return s.of
		}
	}
	if v, unit, ok := length(size); ok && unit != "em" && unit != "%" {
		return v
	}
	return 1
}

// length reads a length in CSS: its unit, and how much it is of the usual
// text size, or of that around it for em and %.
func length(s string) (v float64, unit string, ok bool) {
	for _, u := range []struct {
		name string
		of   float64
	}{{"pt", 1.0 / usualPoints}, {"px", 0.75 / usualPoints}, {"rem", 1}, {"em", 1}, {"%", 0.01}} {
		if number, found := strings.CutSuffix(s, u.name); found {
			if number = strings.TrimSpace(number); strings.Trim(number, "0123456789.") != "" {
				return 0, "", false
			}
			v, err := strconv.ParseFloat(number, 64)
			return v * u.of, u.name, err == nil && v > 0
		}
	}
	return 0, "", false
}

// step is the next larger or smaller of sizes.
func (l Look) step(by int) string {
	at, now := mediumSize, sizeOf(l.Size)
	for i, s := range sizes {
		if math.Abs(s.of-now) < math.Abs(sizes[at].of-now) {
			at = i
		}
	}
	return sizes[min(max(at+by, 1), len(sizes)-1)].word
}

// styled is an open element with the look of the text in it.
type styled struct {
	element string
	look    Look
}

// look is that of the text read next.
func (p *parser) look() Look {
	if n := len(p.styles); n > 0 {
		return p.styles[n-1].look
	}
	return p.base
}

// openLook notes the look inside the element t.
func (p *parser) openLook(t xml.StartElement) {
	p.styles = append(p.styles, styled{strings.ToLower(t.Name.Local), p.look().In(t)})
}

func (p *parser) closeLook(element string) {
	if n := len(p.styles); n > 0 && p.styles[n-1].element == element {
		p.styles = p.styles[:n-1]
	}
}

// In is the look inside t, an element in text with the look l.
func (l Look) In(t xml.StartElement) Look {
	switch name := strings.ToLower(t.Name.Local); name {
	case "html", "body":
		return l // the font of the program that wrote the text
	case "h1", "h2", "h3", "h4", "h5", "h6":
		l.Size = headingWord(int(name[1] - '0'))
	case "big":
		l.Size = l.step(1)
	case "small":
		l.Size = l.step(-1)
	case "font":
		if c, ok := parseColor(attr(t, "color")); ok {
			l.Color = c
		}
		size := strings.TrimSpace(attr(t, "size"))
		if n, err := strconv.Atoi(size); err == nil {
			if size[0] == '+' || size[0] == '-' {
				n = 3 + min(max(n, -10), 10)
			}
			l.Size = sizes[min(max(n, 1), 7)].word
		}
		l.Mono = l.Mono || IsMono(attr(t, "face"))
	}
	for name, value := range Declarations(attr(t, "style")) {
		value = strings.ToLower(value)
		switch name {
		case "color":
			if c, ok := parseColor(value); ok {
				l.Color = c
			}
		case "font-size":
			l.Size = l.parseSize(value)
		case "font-weight":
			weight, _ := strconv.Atoi(value)
			l.Bold = weight >= 600 || strings.HasPrefix(value, "bold")
		case "font-style":
			l.Italic = value == "italic" || strings.HasPrefix(value, "oblique")
		case "text-decoration", "text-decoration-line":
			l.Underline = l.Underline || strings.Contains(value, "underline")
			l.Strike = l.Strike || strings.Contains(value, "line-through")
		case "font-family":
			l.Mono = IsMono(value)
		case "vertical-align":
			l.Script = map[string]string{"sub": "sub", "super": "super"}[value]
		}
	}
	return l
}

// parseSize reads a font size of CSS; one it does not know changes nothing.
func (l Look) parseSize(s string) string {
	switch s {
	case "larger":
		return l.step(1)
	case "smaller":
		return l.step(-1)
	}
	for _, size := range sizes {
		if size.word == s {
			return s
		}
	}
	v, unit, ok := length(s)
	if !ok {
		return l.Size
	}
	if unit == "em" || unit == "%" {
		v *= sizeOf(l.Size)
	}
	if unit == "pt" || unit == "px" {
		return s
	}
	// Bounded, as elements can be nested as often as someone likes.
	return strconv.FormatFloat(min(max(v*usualPoints, 1), 1000), 'f', -1, 32) + "pt"
}

// IsMono reports whether the font family named in CSS is one with letters of
// the same width.
func IsMono(family string) bool {
	family = strings.ToLower(family)
	return strings.Contains(family, "mono") || strings.Contains(family, "courier") || strings.Contains(family, "consolas")
}

// span is the tag that gives text the look, "" if it needs none.
func (l Look) span() string {
	var b strings.Builder
	if l.Color != "" {
		// The alpha is said, too: else Pango takes that of the usual text
		// colour, which is less than full in the light style.
		b.WriteString(` foreground="` + l.Color + `" alpha="100%"`)
	}
	if percent := int(l.ShownSize()*100 + 0.5); percent != 100 {
		b.WriteString(` size="` + strconv.Itoa(percent) + `%"`)
	}
	for _, a := range []struct {
		on   bool
		text string
	}{
		{l.Bold, ` weight="bold"`}, {l.Italic, ` style="italic"`}, {l.Underline, ` underline="single"`},
		{l.Strike, ` strikethrough="true"`}, {l.Mono, ` font_family="monospace"`},
		{l.Script != "", ` font_scale="` + l.Script + `script" baseline_shift="` + l.Script + `script"`},
	} {
		if a.on {
			b.WriteString(a.text)
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return "<span" + b.String() + ">"
}

// Declarations yields the names, in lower case, and values of a style
// attribute.
func Declarations(style string) func(yield func(name, value string) bool) {
	return func(yield func(name, value string) bool) {
		for decl := range strings.SplitSeq(style, ";") {
			name, value, ok := strings.Cut(decl, ":")
			if ok && !yield(strings.ToLower(strings.TrimSpace(name)), strings.TrimSpace(value)) {
				return
			}
		}
	}
}

// parseColor reads a colour of HTML or CSS as #rrggbb. Its opacity does not
// count, but a colour nobody would see is none.
func parseColor(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if c, ok := colornames.Map[s]; ok {
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B), true
	}
	if hex, ok := strings.CutPrefix(s, "#"); ok {
		if _, err := strconv.ParseUint(hex, 16, 64); err != nil {
			return "", false
		}
		switch len(hex) {
		case 3:
			return "#" + string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]}), true
		case 6:
			return s, true
		case 8: // as Qt writes it, the opacity first
			return "#" + hex[2:], hex[:2] != "00"
		}
		return "", false
	}
	name, args, ok := strings.Cut(strings.TrimSuffix(s, ")"), "(")
	if !ok || name != "rgb" && name != "rgba" {
		return "", false
	}
	parts := strings.FieldsFunc(args, func(r rune) bool { return r == ',' || r == ' ' || r == '/' })
	if len(parts) < 3 {
		return "", false
	}
	out := "#"
	for _, part := range parts[:3] {
		number, percent := strings.CutSuffix(part, "%")
		v, err := strconv.ParseFloat(number, 64)
		if err != nil || v != v {
			return "", false
		}
		if percent {
			v = v * 255 / 100
		}
		out += fmt.Sprintf("%02x", int(min(max(v, 0), 255)+0.5))
	}
	if len(parts) > 3 {
		if v, err := strconv.ParseFloat(strings.TrimSuffix(parts[3], "%"), 64); err == nil && v == 0 {
			return "", false
		}
	}
	return out, true
}
