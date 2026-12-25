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
}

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
	if strings.EqualFold(t.Name.Local, "font") {
		if c, ok := parseColor(attr(t, "color")); ok {
			l.color = c
		}
	}
	for name, value := range Declarations(attr(t, "style")) {
		if name == "color" {
			if c, ok := parseColor(value); ok {
				l.color = c
			}
		}
	}
	return l
}

// span is the tag that gives text the look, "" if it needs none.
func (l look) span() string {
	if l == (look{}) {
		return ""
	}
	// The alpha is said, too: else Pango takes that of the usual text
	// colour, which is less than full in the light style.
	return `<span foreground="` + l.color + `" alpha="100%">`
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
