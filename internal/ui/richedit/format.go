package richedit

import (
	"encoding/xml"
	"html"
	"strings"

	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/ui/richtext"
)

// Format is the formatting of text besides its link. The editor keeps all of
// it; colours and sizes it can only take over from HTML.
type Format = richtext.Look

// elements are the formatting that elements give the text in them.
var elements = map[string]func(*Format){
	"b": bold, "strong": bold,
	"i": italic, "em": italic, "cite": italic, "var": italic,
	"u": underline, "ins": underline,
	"s": strike, "strike": strike, "del": strike,
	"code": mono, "tt": mono, "kbd": mono, "samp": mono,
	"sub": func(f *Format) { f.Script = "sub" }, "sup": func(f *Format) { f.Script = "super" },
}

func bold(f *Format)      { f.Bold = true }
func italic(f *Format)    { f.Italic = true }
func underline(f *Format) { f.Underline = true }
func strike(f *Format)    { f.Strike = true }
func mono(f *Format)      { f.Mono = true }

// styled is an open element with the formatting of the text in it.
type styled struct {
	element string
	format  Format
}

func (p *parser) openFormat(t xml.StartElement) {
	f := p.format()
	name := strings.ToLower(t.Name.Local)
	if set := elements[name]; set != nil {
		set(&f)
	}
	f = f.In(t)
	if p.cur.Kind == HeadingLine {
		// Clients built on Qt write out what a heading looks like anyway.
		if !strings.ContainsAny(f.Size, "0123456789") {
			f.Size = ""
		}
		f.Bold = f.Bold && (name == "b" || name == "strong" || p.format().Bold)
	}
	p.formats = append(p.formats, styled{name, f})
}

func (p *parser) closeFormat(element string) {
	if n := len(p.formats); n > 0 && p.formats[n-1].element == element {
		p.formats = p.formats[:n-1]
	}
}

// format is that of the text read next.
func (p *parser) format() Format {
	if n := len(p.formats); n > 0 {
		return p.formats[n-1].format
	}
	return Format{}
}

// besides is the formatting f of text with the link href: a link has its own
// colour and line, also where a client wrote them out.
func besides(f Format, href string) Format {
	if href != "" {
		f.Color, f.Underline = "", false
	}
	return f
}

// Tags are the start and end tags that give text the formatting f.
func Tags(f Format) (start, end string) {
	var style []string
	if f.Color != "" {
		style = append(style, "color:"+f.Color)
	}
	if f.Size != "" {
		style = append(style, "font-size:"+f.Size)
	}
	if len(style) > 0 {
		start, end = `<span style="`+html.EscapeString(strings.Join(style, ";"))+`">`, "</span>"
	}
	for _, e := range []struct {
		on   bool
		name string
	}{
		{f.Bold, "b"}, {f.Italic, "i"}, {f.Underline, "u"}, {f.Strike, "s"}, {f.Mono, "code"},
		{f.Script == "sub", "sub"}, {f.Script == "super", "sup"},
	} {
		if e.on {
			start, end = start+"<"+e.name+">", "</"+e.name+">"+end
		}
	}
	return start, end
}

// formatTags are the marks of formatting in the buffer.
type formatTags struct {
	bold, italic, underline, strike, mono, sub, super *gtk.TextTag
	// colors and sizes have one for each value that came up, and values is
	// what it stands for: the colour shown may be another (richtext.Backdrop).
	colors, sizes map[string]*gtk.TextTag
	values        map[uintptr]string
}

func (e *Editor) newFormatTags() {
	set := func(tag *gtk.TextTag, prop string, value any) { glib.BaseObject(tag).SetObjectProperty(prop, value) }
	f := &e.formatTags
	f.bold = e.newTag("bold", "weight", 700)
	f.italic = e.newTag("italic", "style", pango.StyleItalic)
	f.underline = e.newTag("underline", "underline", pango.UnderlineSingle)
	f.strike = e.newTag("strike", "strikethrough", true)
	f.mono = e.newTag("mono", "family", "monospace")
	f.sub = e.newTag("sub", "rise", -3*pango.SCALE)
	f.super = e.newTag("super", "rise", 5*pango.SCALE)
	set(f.sub, "scale", 0.8)
	set(f.super, "scale", 0.8)
	f.colors, f.sizes, f.values = map[string]*gtk.TextTag{}, map[string]*gtk.TextTag{}, map[uintptr]string{}
}

func (e *Editor) colorTag(color string) *gtk.TextTag {
	f := &e.formatTags
	tag := f.colors[color]
	if tag == nil {
		tag = e.newTag("", "foreground", e.backdrop.Readable(color))
		f.colors[color], f.values[key(tag)] = tag, color
	}
	return tag
}

func (e *Editor) sizeTag(size string) *gtk.TextTag {
	f := &e.formatTags
	tag := f.sizes[size]
	if tag == nil {
		tag = e.newTag("", "scale", Format{Size: size}.ShownSize())
		f.sizes[size], f.values[key(tag)] = tag, size
	}
	return tag
}

// showColors adapts the colours to the background, which may have changed.
func (e *Editor) showColors() {
	for color, tag := range e.formatTags.colors {
		glib.BaseObject(tag).SetObjectProperty("foreground", e.backdrop.Readable(color))
	}
}

// clearFormat takes all formatting off the text between start and end.
func (e *Editor) clearFormat(start, end *gtk.TextIter) {
	tags := &e.formatTags
	for _, tag := range []*gtk.TextTag{tags.bold, tags.italic, tags.underline, tags.strike, tags.mono, tags.sub, tags.super} {
		e.buffer.RemoveTag(tag, start, end)
	}
	for _, tag := range tags.colors {
		e.buffer.RemoveTag(tag, start, end)
	}
	for _, tag := range tags.sizes {
		e.buffer.RemoveTag(tag, start, end)
	}
}

// applyFormat gives text without formatting between start and end that of f.
func (e *Editor) applyFormat(f Format, start, end *gtk.TextIter) {
	tags := &e.formatTags
	for _, t := range []struct {
		tag *gtk.TextTag
		on  bool
	}{
		{tags.bold, f.Bold}, {tags.italic, f.Italic}, {tags.underline, f.Underline}, {tags.strike, f.Strike}, {tags.mono, f.Mono},
		{tags.sub, f.Script == "sub"}, {tags.super, f.Script == "super"},
	} {
		if t.on {
			e.buffer.ApplyTag(t.tag, start, end)
		}
	}
	if f.Color != "" {
		e.buffer.ApplyTag(e.colorTag(f.Color), start, end)
	}
	if f.Size != "" {
		e.buffer.ApplyTag(e.sizeTag(f.Size), start, end)
	}
}

// formatAt is the formatting of the character at it, and its link.
func (e *Editor) formatAt(it *gtk.TextIter) (f Format, href string) {
	tags := &e.formatTags
	for _, tag := range it.Tags() {
		switch k := key(tag); k {
		case key(tags.bold):
			f.Bold = true
		case key(tags.italic):
			f.Italic = true
		case key(tags.underline):
			f.Underline = true
		case key(tags.strike):
			f.Strike = true
		case key(tags.mono):
			f.Mono = true
		case key(tags.sub):
			f.Script = "sub"
		case key(tags.super):
			f.Script = "super"
		default:
			value := tags.values[k]
			switch {
			case value == "":
				if h, ok := e.links[k]; ok {
					href = h
				}
			case value[0] == '#':
				f.Color = value
			default:
				f.Size = value
			}
		}
	}
	return besides(f, href), href
}
