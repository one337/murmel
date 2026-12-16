package richedit

import (
	"strings"
	"weak"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gdkpixbuf/v2"
	gioglib "github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/weakref"
)

const bullet = "• "

// Editor is a text view with the formatting of the document model: bold,
// italic, heading, bullet list, link and image. The editor that shows it
// places the view, the bold and italic buttons and the swatch.
// The closures of its widgets and its buffer reach it through a weak
// pointer (see internal/ui/weakref): it lives as long as its owner holds
// it.
type Editor struct {
	self   weak.Pointer[Editor]
	view   *gtk.TextView
	buffer *gtk.TextBuffer

	bold, italic, heading, item, bulletTag *gtk.TextTag
	links                                  map[uintptr]string // link tag → href
	linkTags                               []*gtk.TextTag
	// swatch is an invisible box whose style colour is the link colour
	// (style.css): a text tag cannot use CSS.
	swatch  *gtk.Box
	images  map[uintptr][]byte // texture → image file
	imagePx int

	boldBtn, italicBtn *gtk.ToggleButton
	typing             struct{ bold, italic bool }
	pending            struct {
		active    bool
		offset, n int
	}
	busy    bool // the editor itself is changing the buffer
	changed func()
}

// New returns an empty editor; images in it are at most imagePx wide.
func New(imagePx int) *Editor {
	e := &Editor{
		imagePx: imagePx,
		links:   map[uintptr]string{},
		images:  map[uintptr][]byte{},
	}
	e.self = weak.Make(e)
	ws := e.self
	e.buffer = gtk.NewTextBuffer(nil)
	e.bold = e.newTag("bold", "weight", 700)
	e.italic = e.newTag("italic", "style", pango.StyleItalic)
	e.heading = e.newTag("heading", "weight", 700)
	glib.BaseObject(e.heading).SetObjectProperty("scale", 1.3)
	glib.BaseObject(e.heading).SetObjectProperty("pixels-above-lines", 6)
	e.item = e.newTag("item", "left-margin", 28)
	glib.BaseObject(e.item).SetObjectProperty("indent", -14)
	e.bulletTag = e.newTag("bullet", "editable", false)
	e.swatch = gtk.NewBox(gtk.OrientationHorizontal, 0)
	e.swatch.AddCSSClass("link-color-swatch")
	e.swatch.SetVisible(false)

	e.buffer.ConnectInsertText(func(at *gtk.TextIter, text string, _ int) {
		e := ws.Value()
		if e == nil || e.busy {
			return
		}
		e.pending.active = true
		e.pending.offset = at.Offset()
		e.pending.n = len([]rune(text))
	})
	e.buffer.ConnectChanged(e.on(func(e *Editor) {
		if e.pending.active && !e.busy {
			e.pending.active = false
			e.afterInsert(e.pending.offset, e.pending.n)
		}
		e.notify()
	}))
	e.buffer.ConnectMarkSet(func(_ *gtk.TextIter, mark *gtk.TextMark) {
		if e := ws.Value(); e != nil && mark.Name() == "insert" {
			e.syncButtons()
		}
	})

	e.view = gtk.NewTextViewWithBuffer(e.buffer)
	e.view.SetWrapMode(gtk.WrapWordChar)
	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		e := ws.Value()
		return e != nil && e.onKey(keyval, state)
	})
	e.view.AddController(keys)

	e.boldBtn = e.styleToggle("format-text-bold-symbolic", i18n.Tr("Bold (Ctrl+B)"), e.bold, func(e *Editor, on bool) { e.typing.bold = on })
	e.italicBtn = e.styleToggle("format-text-italic-symbolic", i18n.Tr("Italic (Ctrl+I)"), e.italic, func(e *Editor, on bool) { e.typing.italic = on })

	// Link marks follow the link colour while the view is shown.
	var styleWatch []glib.SignalHandle
	sm := adw.StyleManagerGetDefault()
	// A change of style is announced before the new style is computed:
	// the swatch has the new colour only after that.
	recolour := func() {
		gioglib.IdleAdd(func() {
			if e := ws.Value(); e != nil {
				e.recolourLinks()
			}
		})
	}
	e.view.ConnectMap(func() {
		recolour()
		for _, prop := range []string{"dark", "accent-color-rgba", "high-contrast"} {
			styleWatch = append(styleWatch, sm.NotifyProperty(prop, recolour))
		}
	})
	e.view.ConnectUnmap(func() {
		for _, h := range styleWatch {
			sm.HandlerDisconnect(h)
		}
		styleWatch = nil
	})
	return e
}

// onKey handles the editor's shortcuts.
func (e *Editor) onKey(keyval uint, state gdk.ModifierType) bool {
	if state&gdk.ControlMask == 0 {
		return false
	}
	switch keyval {
	case gdk.KEY_b, gdk.KEY_B:
		e.boldBtn.SetActive(!e.boldBtn.Active())
	case gdk.KEY_i, gdk.KEY_I:
		e.italicBtn.SetActive(!e.italicBtn.Active())
	default:
		return false
	}
	return true
}

// View is the text view.
func (e *Editor) View() *gtk.TextView { return e.view }

// Buffer is the view's text buffer.
func (e *Editor) Buffer() *gtk.TextBuffer { return e.buffer }

// Swatch must be placed in the same window as the view: links take its
// colour.
func (e *Editor) Swatch() *gtk.Box { return e.swatch }

// BoldButton formats the selection, or what is typed next, bold.
func (e *Editor) BoldButton() *gtk.ToggleButton { return e.boldBtn }

// ItalicButton formats the selection, or what is typed next, italic.
func (e *Editor) ItalicButton() *gtk.ToggleButton { return e.italicBtn }

// OnChange sets what runs after every change of the text or its
// formatting.
func (e *Editor) OnChange(f func()) { e.changed = f }

func (e *Editor) notify() {
	if e.changed != nil {
		e.changed()
	}
}

// on returns a callback that runs fn with the editor while it exists.
func (e *Editor) on(fn func(e *Editor)) func() {
	ws := e.self
	return func() {
		if e := ws.Value(); e != nil {
			fn(e)
		}
	}
}

func (e *Editor) newTag(name, prop string, value any) *gtk.TextTag {
	t := gtk.NewTextTag(name)
	glib.BaseObject(t).SetObjectProperty(prop, value)
	e.buffer.TagTable().Add(t)
	return t
}

func key(o any) uintptr { return glib.BaseObject(o.(glib.Objector)).Native() }

// styleToggle formats the selection, or what is typed next without one.
func (e *Editor) styleToggle(icon, tooltip string, tag *gtk.TextTag, setTyping func(e *Editor, on bool)) *gtk.ToggleButton {
	b := gtk.NewToggleButton()
	b.AddCSSClass("flat")
	b.SetIconName(icon)
	b.SetTooltipText(tooltip)
	self := weakref.New(b)
	b.ConnectToggled(e.on(func(e *Editor) {
		b, ok := self.Get()
		if !ok || e.busy {
			return
		}
		on := b.Active()
		setTyping(e, on)
		if start, end, ok := e.buffer.SelectionBounds(); ok {
			if on {
				e.buffer.ApplyTag(tag, start, end)
			} else {
				e.buffer.RemoveTag(tag, start, end)
			}
		}
		e.view.GrabFocus()
	}))
	return b
}

// syncButtons shows the formatting at the cursor.
func (e *Editor) syncButtons() {
	if e.boldBtn == nil {
		return
	}
	it := e.buffer.IterAtMark(e.buffer.GetInsert())
	if !it.StartsLine() {
		it.BackwardChar()
	}
	e.busy = true
	e.typing.bold, e.typing.italic = it.HasTag(e.bold), it.HasTag(e.italic)
	e.boldBtn.SetActive(e.typing.bold)
	e.italicBtn.SetActive(e.typing.italic)
	e.busy = false
}

// afterInsert formats typed text like its surroundings: the pending
// bold/italic, the line's heading/list tag, and a new list item after
// Enter in a list (Enter on an empty item ends the list).
func (e *Editor) afterInsert(offset, n int) {
	e.busy = true
	defer func() { e.busy = false }()
	start := e.buffer.IterAtOffset(offset)
	end := e.buffer.IterAtOffset(offset + n)
	for _, f := range []struct {
		tag *gtk.TextTag
		on  bool
	}{{e.bold, e.typing.bold}, {e.italic, e.typing.italic}} {
		if f.on {
			e.buffer.ApplyTag(f.tag, start, end)
		} else {
			e.buffer.RemoveTag(f.tag, start, end)
		}
	}
	text := e.buffer.Text(start, end, true)
	firstLine := start.Line()
	kind := e.lineTag(firstLine)
	if kind != nil {
		e.applyLine(firstLine, kind)
	}
	if !strings.Contains(text, "\n") {
		return
	}
	lastLine := e.buffer.IterAtOffset(offset + n).Line()
	switch kind {
	case e.item:
		if e.lineText(firstLine) == "" {
			// Enter on an empty item: the list ends.
			e.clearLine(firstLine)
			e.clearLine(lastLine)
			return
		}
		for l := firstLine + 1; l <= lastLine; l++ {
			e.makeItem(l)
		}
	case e.heading:
		for l := firstLine + 1; l <= lastLine; l++ {
			e.clearLine(l)
		}
	}
}

// lineBounds returns the start and end (before the newline) of line.
func (e *Editor) lineBounds(line int) (*gtk.TextIter, *gtk.TextIter) {
	start, _ := e.buffer.IterAtLine(line)
	end := start.Copy()
	if !end.EndsLine() {
		end.ForwardToLineEnd()
	}
	return start, end
}

// lineTag is the line's heading or item tag (nil for a paragraph).
func (e *Editor) lineTag(line int) *gtk.TextTag {
	start, end := e.lineBounds(line)
	for it := start.Copy(); it.Compare(end) < 0; it.ForwardChar() {
		if it.HasTag(e.heading) {
			return e.heading
		}
		if it.HasTag(e.item) {
			return e.item
		}
	}
	return nil
}

// lineText is the line's text without the bullet.
func (e *Editor) lineText(line int) string {
	start, end := e.lineBounds(line)
	return strings.TrimSpace(strings.TrimPrefix(e.buffer.Text(start, end, true), bullet))
}

func (e *Editor) applyLine(line int, tag *gtk.TextTag) {
	start, end := e.lineBounds(line)
	end.ForwardChar() // include the newline so the margin covers the line
	e.buffer.ApplyTag(tag, start, end)
}

// clearLine makes line a plain paragraph (removing a bullet).
func (e *Editor) clearLine(line int) {
	start, end := e.lineBounds(line)
	if e.buffer.Text(start, end, true) != "" && start.HasTag(e.bulletTag) {
		bEnd := start.Copy()
		bEnd.ForwardChars(len([]rune(bullet)))
		e.buffer.Delete(start, bEnd)
		start, end = e.lineBounds(line)
	}
	end.ForwardChar()
	e.buffer.RemoveTag(e.heading, start, end)
	e.buffer.RemoveTag(e.item, start, end)
}

func (e *Editor) makeItem(line int) {
	start, _ := e.lineBounds(line)
	if !start.HasTag(e.bulletTag) {
		off := start.Offset()
		e.buffer.Insert(start, bullet)
		bs := e.buffer.IterAtOffset(off)
		be := e.buffer.IterAtOffset(off + len([]rune(bullet)))
		e.buffer.ApplyTag(e.bulletTag, bs, be)
	}
	ls, le := e.lineRange(line)
	e.buffer.RemoveTag(e.heading, ls, le)
	e.applyLine(line, e.item)
}

func (e *Editor) lineRange(line int) (*gtk.TextIter, *gtk.TextIter) {
	start, end := e.lineBounds(line)
	end.ForwardChar()
	return start, end
}

// ToggleHeading makes the selected lines (or the cursor's line) headings,
// or paragraphs again if they all are headings.
func (e *Editor) ToggleHeading() { e.toggleLines(e.heading) }

// ToggleList makes the selected lines (or the cursor's line) list items,
// or paragraphs again if they all are items.
func (e *Editor) ToggleList() { e.toggleLines(e.item) }

func (e *Editor) toggleLines(tag *gtk.TextTag) {
	e.busy = true
	defer func() { e.busy = false }()
	start, end, ok := e.buffer.SelectionBounds()
	if !ok {
		start = e.buffer.IterAtMark(e.buffer.GetInsert())
		end = start
	}
	first, last := start.Line(), end.Line()
	all := true
	for l := first; l <= last; l++ {
		if e.lineTag(l) != tag {
			all = false
		}
	}
	for l := first; l <= last; l++ {
		if e.isImageLine(l) {
			continue
		}
		e.clearLine(l)
		if all {
			continue
		}
		if tag == e.item {
			e.makeItem(l)
		} else if e.lineText(l) != "" {
			e.applyLine(l, tag)
		}
	}
	e.notify()
}

func (e *Editor) isImageLine(line int) bool {
	start, _ := e.lineBounds(line)
	return start.Paintable() != nil
}

// --- links ---------------------------------------------------------------

// newLinkTag is the underlined mark of a link to href, in the link colour.
func (e *Editor) newLinkTag(href string) *gtk.TextTag {
	tag := gtk.NewTextTag("")
	glib.BaseObject(tag).SetObjectProperty("underline", pango.UnderlineSingle)
	if c := e.swatch.Color(); c != nil {
		glib.BaseObject(tag).SetObjectProperty("foreground", c.String())
	}
	e.buffer.TagTable().Add(tag)
	e.links[key(tag)] = href
	e.linkTags = append(e.linkTags, tag)
	return tag
}

// recolourLinks gives every link mark the current link colour.
func (e *Editor) recolourLinks() {
	c := e.swatch.Color()
	if c == nil {
		return
	}
	for _, tag := range e.linkTags {
		glib.BaseObject(tag).SetObjectProperty("foreground", c.String())
	}
}

// SelectedLink reports whether text is selected and the address of the
// link at the selection's start ("" for none).
func (e *Editor) SelectedLink() (href string, selected bool) {
	start, _, ok := e.buffer.SelectionBounds()
	if !ok {
		return "", false
	}
	href, _ = e.linkAt(start)
	return href, true
}

// SetLink links the selected text to href, or removes its links for "".
// Without a selection it does nothing.
func (e *Editor) SetLink(href string) {
	start, end, ok := e.buffer.SelectionBounds()
	if !ok {
		return
	}
	e.removeLinks(start, end)
	if href != "" {
		e.buffer.ApplyTag(e.newLinkTag(href), start, end)
	}
	e.notify()
}

func (e *Editor) linkAt(it *gtk.TextIter) (string, *gtk.TextTag) {
	for _, t := range it.Tags() {
		if href, ok := e.links[key(t)]; ok {
			return href, t
		}
	}
	return "", nil
}

func (e *Editor) removeLinks(start, end *gtk.TextIter) {
	for k := range e.links {
		e.buffer.TagTable().ForEach(func(t *gtk.TextTag) {
			if key(t) == k {
				e.buffer.RemoveTag(t, start, end)
			}
		})
	}
}

// --- images ----------------------------------------------------------------

// InsertImageAtCursor puts the image file data on its own line at the
// cursor; it reports false if data is no image.
func (e *Editor) InsertImageAtCursor(data []byte) bool {
	e.busy = true
	defer func() { e.busy = false }()
	it := e.buffer.IterAtMark(e.buffer.GetInsert())
	if !it.StartsLine() {
		it.ForwardToLineEnd()
		e.buffer.Insert(it, "\n")
	}
	if !e.insertImage(it, data) {
		return false
	}
	if !it.EndsLine() || it.IsEnd() {
		e.buffer.Insert(it, "\n")
	}
	e.notify()
	return true
}

// insertImage inserts a scaled-down view of data at it (advancing it).
func (e *Editor) insertImage(it *gtk.TextIter, data []byte) bool {
	loader := gdkpixbuf.NewPixbufLoader()
	if err := loader.Write(data); err != nil {
		return false
	}
	if err := loader.Close(); err != nil {
		return false
	}
	pb := loader.Pixbuf()
	if pb == nil {
		return false
	}
	if w, h := pb.Width(), pb.Height(); w > e.imagePx {
		pb = pb.ScaleSimple(e.imagePx, max(1, h*e.imagePx/w), gdkpixbuf.InterpBilinear)
	}
	tex := gdk.NewTextureForPixbuf(pb) //nolint:staticcheck // no Go binding for glycin yet; GTK 4.24 still has it
	e.images[key(tex)] = data
	e.buffer.InsertPaintable(it, tex)
	return true
}

// --- model <-> buffer ------------------------------------------------------

// Load appends lines to the buffer and marks it unmodified.
func (e *Editor) Load(lines []Line) {
	e.busy = true
	defer func() { e.busy = false }()
	for i, l := range lines {
		if i > 0 {
			e.buffer.Insert(e.buffer.EndIter(), "\n")
		}
		line := e.buffer.EndIter().Line()
		if l.Kind == ImageLine {
			e.insertImage(e.buffer.EndIter(), l.Image)
			continue
		}
		for _, r := range l.Runs {
			off := e.buffer.EndIter().Offset()
			e.buffer.Insert(e.buffer.EndIter(), r.Text)
			start, end := e.buffer.IterAtOffset(off), e.buffer.EndIter()
			if r.Bold {
				e.buffer.ApplyTag(e.bold, start, end)
			}
			if r.Italic {
				e.buffer.ApplyTag(e.italic, start, end)
			}
			if r.Link != "" {
				e.buffer.ApplyTag(e.newLinkTag(r.Link), start, end)
			}
		}
		switch l.Kind {
		case HeadingLine:
			e.applyLine(line, e.heading)
		case ItemLine:
			e.makeItem(line)
		}
	}
	e.buffer.SetModified(false)
}

// Lines reads the buffer back into the document model.
func (e *Editor) Lines() []Line {
	var out []Line
	for l := 0; l < e.buffer.LineCount(); l++ {
		start, end := e.lineBounds(l)
		line := Line{}
		switch e.lineTag(l) {
		case e.heading:
			line.Kind = HeadingLine
		case e.item:
			line.Kind = ItemLine
		}
		var cur Run
		var text []rune
		flush := func() {
			if len(text) > 0 {
				cur.Text = string(text)
				line.Runs = append(line.Runs, cur)
				text = text[:0]
			}
		}
		for it := start.Copy(); it.Compare(end) < 0; it.ForwardChar() {
			if p := it.Paintable(); p != nil {
				flush()
				if len(line.Runs) > 0 {
					out = append(out, line)
				}
				if data, ok := e.images[key(p)]; ok {
					out = append(out, Line{Kind: ImageLine, Image: data})
				}
				line = Line{Kind: line.Kind}
				continue
			}
			if it.HasTag(e.bulletTag) {
				continue
			}
			href, _ := e.linkAt(it)
			r := Run{Bold: it.HasTag(e.bold), Italic: it.HasTag(e.italic), Link: href}
			if r != (Run{Bold: cur.Bold, Italic: cur.Italic, Link: cur.Link}) {
				flush()
				cur = r
			}
			text = append(text, rune(it.Char())) //nolint:gosec // a Unicode code point from GTK
		}
		flush()
		if len(line.Runs) > 0 || line.Kind == ParaLine && !e.isImageLine(l) {
			out = append(out, line)
		}
	}
	return trimLines(out)
}

// HTML is the edited text.
func (e *Editor) HTML() string { return HTML(e.Lines()) }

// Changed reports whether the user edited the text since Load.
func (e *Editor) Changed() bool { return e.buffer.Modified() }
