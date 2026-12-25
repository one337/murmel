package richtext

import (
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/image/colornames"
)

// look is the formatting of text that is no element of its own in Pango:
// what the style of an element says.
type look struct {
	color string // #rrggbb as sent, "" for the usual one
	// size is that of the text in relation to the usual one as sent, 0 for
	// the usual one.
	size float64

	bold, italic, underline, strike, mono bool
	// script is "subscript", "superscript" or "".
	script string
}

// Text is shown between these sizes, whatever was sent: small text can be
// read, and large text leaves room for others.
const (
	minSize = 0.8
	maxSize = 1.5
)

// headingSizes are the sizes of h1 to h6, and sizeWords those CSS has words
// for, as Qt shows them.
var (
	headingSizes = [...]float64{2, 1.5, 1.2, 1, 0.8, 0.7}
	sizeWords    = map[string]float64{
		"xx-small": 0.7, "x-small": 0.7, "small": 0.8, "medium": 1, "large": 1.2, "x-large": 1.5, "xx-large": 2, "xxx-large": 2.4,
	}
	// fontSizes are the sizes 1 to 7 of the font element.
	fontSizes = [...]float64{0.7, 0.8, 1, 1.2, 1.5, 2, 2.4}
)

// usualPoints is the text size that lengths are measured against: what
// clients built on Qt have by default on most desktops.
const usualPoints = 10

// HeadingSize is how large a heading of the level 1 to 6 is shown.
func HeadingSize(level int) float64 { return shownSize(headingSizes[level-1]) }

func shownSize(size float64) float64 { return min(max(size, minSize), maxSize) }

// styled is an open element with the look of the text in it.
type styled struct {
	element string
	look    look
}

// look is that of the text read next.
func (p *parser) look() look {
	if n := len(p.styles); n > 0 {
		return p.styles[n-1].look
	}
	return p.base
}

// openLook notes the look inside the element t.
func (p *parser) openLook(t xml.StartElement) {
	p.styles = append(p.styles, styled{strings.ToLower(t.Name.Local), p.look().in(t)})
}

func (p *parser) closeLook(element string) {
	if n := len(p.styles); n > 0 && p.styles[n-1].element == element {
		p.styles = p.styles[:n-1]
	}
}

// in is the look inside t, an element in text with the look l.
func (l look) in(t xml.StartElement) look {
	switch name := strings.ToLower(t.Name.Local); name {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		l.size = headingSizes[name[1]-'1']
	case "big":
		l.size = l.scaled(1.2)
	case "small":
		l.size = l.scaled(1 / 1.2)
	case "font":
		if c, ok := parseColor(attr(t, "color")); ok {
			l.color = c
		}
		size := strings.TrimSpace(attr(t, "size"))
		if n, err := strconv.Atoi(size); err == nil {
			if size[0] == '+' || size[0] == '-' {
				n = 3 + min(max(n, -10), 10)
			}
			l.size = fontSizes[min(max(n, 1), len(fontSizes))-1]
		}
		l.mono = l.mono || IsMono(attr(t, "face"))
	}
	for name, value := range Declarations(attr(t, "style")) {
		value = strings.ToLower(value)
		switch name {
		case "color":
			if c, ok := parseColor(value); ok {
				l.color = c
			}
		case "font-size":
			l.size = l.parseSize(value)
		case "font-weight":
			weight, _ := strconv.Atoi(value)
			l.bold = weight >= 600 || strings.HasPrefix(value, "bold")
		case "font-style":
			l.italic = value == "italic" || strings.HasPrefix(value, "oblique")
		case "text-decoration", "text-decoration-line":
			l.underline = l.underline || strings.Contains(value, "underline")
			l.strike = l.strike || strings.Contains(value, "line-through")
		case "font-family":
			l.mono = IsMono(value)
		case "vertical-align":
			l.script = map[string]string{"sub": "subscript", "super": "superscript"}[value]
		}
	}
	return l
}

// scaled is the size of text that is by times larger than that around it.
func (l look) scaled(by float64) float64 {
	if l.size == 0 {
		return by
	}
	return l.size * by
}

// parseSize reads a font size of CSS; one it does not know changes nothing.
func (l look) parseSize(s string) float64 {
	if size, ok := sizeWords[s]; ok {
		return size
	}
	switch s {
	case "larger":
		return l.scaled(1.2)
	case "smaller":
		return l.scaled(1 / 1.2)
	}
	for _, unit := range []struct {
		name     string
		of       float64 // one of it in relation to the usual size
		relative bool    // to the text around it
	}{{"pt", 1.0 / usualPoints, false}, {"px", 0.75 / usualPoints, false}, {"rem", 1, false}, {"em", 1, true}, {"%", 0.01, true}} {
		number, ok := strings.CutSuffix(s, unit.name)
		if !ok {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(number), 64)
		if err != nil || !(v > 0) {
			break
		}
		if unit.relative {
			return l.scaled(v * unit.of)
		}
		return v * unit.of
	}
	return l.size
}

// IsMono reports whether the font family named in CSS is one with letters of
// the same width.
func IsMono(family string) bool {
	family = strings.ToLower(family)
	return strings.Contains(family, "mono") || strings.Contains(family, "courier") || strings.Contains(family, "consolas")
}

// span is the tag that gives text the look, "" if it needs none.
func (l look) span() string {
	var b strings.Builder
	if l.color != "" {
		// The alpha is said, too: else Pango takes that of the usual text
		// colour, which is less than full in the light style.
		b.WriteString(` foreground="` + l.color + `" alpha="100%"`)
	}
	if l.size != 0 {
		if percent := int(shownSize(l.size)*100 + 0.5); percent != 100 {
			b.WriteString(` size="` + strconv.Itoa(percent) + `%"`)
		}
	}
	for _, a := range []struct {
		on   bool
		text string
	}{
		{l.bold, ` weight="bold"`}, {l.italic, ` style="italic"`}, {l.underline, ` underline="single"`},
		{l.strike, ` strikethrough="true"`}, {l.mono, ` font_family="monospace"`},
		{l.script != "", ` font_scale="` + l.script + `" baseline_shift="` + l.script + `"`},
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
