package admin

import (
	"log/slog"
	"strings"
	"weak"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gdkpixbuf/v2"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	gioglib "github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/logerr"
	"github.com/one337/murmel/internal/ui/chat"
	"github.com/one337/murmel/internal/ui/gfileio"
	"github.com/one337/murmel/internal/ui/richtext"
	"github.com/one337/murmel/internal/ui/weakref"
)

const (
	// descImagePx bounds images inside the editor (the preview and the
	// channel header show them larger).
	descImagePx = 320
	// defaultDescLimit is murmur's default for text with images.
	defaultDescLimit = 131072
	bullet           = "• "
	previewDelayMs   = 250
)

// descEditor edits a channel description with the toolbar's formatting
// only (see descdoc.go): bold, italic, heading, bullet list, link, image.
// A live preview renders the result as the channel header will.
// descEditor is held by the channel editor; the closures of its widgets
// and its buffer reach it through a weak pointer (see internal/ui/weakref).
type descEditor struct {
	self    weak.Pointer[descEditor]
	root    *gtk.Box
	view    *gtk.TextView
	buffer  *gtk.TextBuffer
	preview *gtk.Box
	status  *gtk.Label
	layout  *adw.MultiLayoutView // "wide" or "narrow"
	pvHead  []gtk.Widgetter      // the preview's title, not needed beside the switcher

	bold, italic, heading, item, bulletTag *gtk.TextTag
	links                                  map[uintptr]string // link tag → href
	linkTags                               []*gtk.TextTag
	// linkSwatch is an invisible box whose style colour is the link colour
	// (style.css): a text tag cannot use CSS.
	linkSwatch *gtk.Box
	images     map[uintptr][]byte // texture → image file

	boldBtn, italicBtn *gtk.ToggleButton
	typing             struct{ bold, italic bool }
	pending            struct {
		active    bool
		offset, n int
	}
	busy        bool // the editor itself is changing the buffer
	limit       int
	original    string
	previewTick glib.SourceHandle
}

func newDescEditor(html string, limit int) *descEditor {
	if limit <= 0 {
		limit = defaultDescLimit
	}
	e := &descEditor{
		limit:    limit,
		original: html,
		links:    map[uintptr]string{},
		images:   map[uintptr][]byte{},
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
	e.linkSwatch = gtk.NewBox(gtk.OrientationHorizontal, 0)
	e.linkSwatch.AddCSSClass("link-color-swatch")
	e.linkSwatch.SetVisible(false)

	e.buffer.ConnectInsertText(func(at *gtk.TextIter, text string, _ int) {
		e := ws.Value()
		if e == nil || e.busy {
			return
		}
		e.pending.active = true
		e.pending.offset = at.Offset()
		e.pending.n = len([]rune(text))
	})
	e.buffer.ConnectChanged(e.on(func(e *descEditor) {
		if e.pending.active && !e.busy {
			e.pending.active = false
			e.afterInsert(e.pending.offset, e.pending.n)
		}
		e.schedulePreview()
	}))
	e.buffer.ConnectMarkSet(func(_ *gtk.TextIter, mark *gtk.TextMark) {
		if e := ws.Value(); e != nil && mark.Name() == "insert" {
			e.syncButtons()
		}
	})

	e.view = gtk.NewTextViewWithBuffer(e.buffer)
	e.view.SetWrapMode(gtk.WrapWordChar)
	e.view.SetTopMargin(12)
	e.view.SetBottomMargin(12)
	e.view.SetLeftMargin(12)
	e.view.SetRightMargin(12)
	e.view.SetVExpand(true)
	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		e := ws.Value()
		if e == nil || state&gdk.ControlMask == 0 {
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
	})
	e.view.AddController(keys)

	e.load(parseDescription(html))

	// --- toolbar
	toolbar := gtk.NewBox(gtk.OrientationHorizontal, 2)
	toolbar.AddCSSClass("toolbar")
	e.boldBtn = e.styleToggle("format-text-bold-symbolic", i18n.Tr("Bold (Ctrl+B)"), e.bold, func(e *descEditor, on bool) { e.typing.bold = on })
	e.italicBtn = e.styleToggle("format-text-italic-symbolic", i18n.Tr("Italic (Ctrl+I)"), e.italic, func(e *descEditor, on bool) { e.typing.italic = on })
	toolbar.Append(e.boldBtn)
	toolbar.Append(e.italicBtn)
	toolbar.Append(gtk.NewSeparator(gtk.OrientationVertical))
	headingBtn := gtk.NewButton()
	headingBtn.AddCSSClass("flat")
	hLabel := gtk.NewLabel("")
	hLabel.SetMarkup("<b>H</b>")
	headingBtn.SetChild(hLabel)
	headingBtn.SetTooltipText(i18n.Tr("Heading"))
	headingBtn.ConnectClicked(e.on(func(e *descEditor) {
		e.toggleLines(e.heading)
		e.view.GrabFocus()
	}))
	toolbar.Append(headingBtn)
	toolbar.Append(e.button("view-list-bullet-symbolic", "view-list-symbolic", i18n.Tr("Bullet list"), func(e *descEditor) { e.toggleLines(e.item) }))
	toolbar.Append(e.linkButton())
	toolbar.Append(e.button("insert-image-symbolic", "image-x-generic-symbolic", i18n.Tr("Insert image…"), (*descEditor).pickImage))

	edScroll := gtk.NewScrolledWindow()
	edScroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	edScroll.SetChild(e.view)
	edScroll.SetVExpand(true)

	editor := gtk.NewBox(gtk.OrientationVertical, 0)
	editor.AddCSSClass("card")
	editor.AddCSSClass("desc-editor")
	editor.SetOverflow(gtk.OverflowHidden)
	editor.SetHExpand(true)
	editor.Append(toolbar)
	editor.Append(gtk.NewSeparator(gtk.OrientationHorizontal))
	editor.Append(edScroll)

	e.preview = gtk.NewBox(gtk.OrientationVertical, 0)
	e.preview.SetMarginTop(12)
	e.preview.SetMarginBottom(12)
	e.preview.SetMarginStart(12)
	e.preview.SetMarginEnd(12)
	pvScroll := gtk.NewScrolledWindow()
	pvScroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	pvView := richtext.NewViewport()
	pvView.SetChild(e.preview)
	pvScroll.SetChild(pvView)
	pvScroll.SetVExpand(true)
	pvTitle := gtk.NewLabel(i18n.Tr("Preview"))
	pvTitle.AddCSSClass("heading")
	pvTitle.SetXAlign(0)
	pvTitle.SetMarginStart(12)
	pvTitle.SetMarginTop(10)
	pvTitle.SetMarginBottom(6)
	pvSep := gtk.NewSeparator(gtk.OrientationHorizontal)
	e.pvHead = []gtk.Widgetter{pvTitle, pvSep}
	preview := gtk.NewBox(gtk.OrientationVertical, 0)
	preview.AddCSSClass("card")
	preview.SetHExpand(true)
	preview.Append(pvTitle)
	preview.Append(pvSep)
	preview.Append(pvScroll)

	// Wide, editor and preview stand side by side; narrow, a switcher
	// shows one of them at a time.
	panes := gtk.NewBox(gtk.OrientationHorizontal, 12)
	panes.SetHomogeneous(true)
	panes.Append(adw.NewLayoutSlot("editor"))
	panes.Append(adw.NewLayoutSlot("preview"))
	wide := adw.NewLayout(panes)
	wide.SetName("wide")

	tabs := adw.NewViewStack()
	tabs.SetVExpand(true)
	// TRANSLATORS: Switcher of the channel description in narrow windows:
	// the page to write the description; the other one is "Preview".
	tabs.AddTitled(adw.NewLayoutSlot("editor"), "edit", i18n.Tr("Edit"))
	tabs.AddTitled(adw.NewLayoutSlot("preview"), "preview", i18n.Tr("Preview"))
	switcher := adw.NewInlineViewSwitcher()
	switcher.SetStack(tabs)
	switcher.SetHAlign(gtk.AlignCenter)
	single := gtk.NewBox(gtk.OrientationVertical, 10)
	single.Append(switcher)
	single.Append(tabs)
	narrow := adw.NewLayout(single)
	narrow.SetName("narrow")

	e.layout = adw.NewMultiLayoutView()
	e.layout.SetVExpand(true)
	e.layout.AddLayout(wide)
	e.layout.AddLayout(narrow)
	e.layout.SetChild("editor", editor)
	e.layout.SetChild("preview", preview)
	e.layout.SetLayoutName("wide")

	hint := gtk.NewLabel(i18n.Tr("An image at the very start that is at least 480 px wide is shown as a banner across the channel header."))
	hint.AddCSSClass("dimmed")
	hint.AddCSSClass("caption")
	hint.SetWrap(true)
	hint.SetXAlign(0)
	e.status = gtk.NewLabel("")
	e.status.AddCSSClass("caption")
	e.status.SetXAlign(1)
	foot := gtk.NewBox(gtk.OrientationHorizontal, 12)
	hint.SetHExpand(true)
	foot.Append(hint)
	foot.Append(e.status)

	e.root = gtk.NewBox(gtk.OrientationVertical, 10)
	e.root.SetMarginTop(12)
	e.root.SetMarginBottom(12)
	e.root.SetMarginStart(12)
	e.root.SetMarginEnd(12)
	e.root.Append(e.layout)
	e.root.Append(foot)
	e.root.Append(e.linkSwatch)
	// Link marks follow the link colour while the editor is shown.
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
	e.root.ConnectMap(func() {
		recolour()
		for _, prop := range []string{"dark", "accent-color-rgba", "high-contrast"} {
			styleWatch = append(styleWatch, sm.NotifyProperty(prop, recolour))
		}
	})
	e.root.ConnectUnmap(func() {
		for _, h := range styleWatch {
			sm.HandlerDisconnect(h)
		}
		styleWatch = nil
	})
	// Loading the description scheduled a preview like an edit; the one
	// built here is enough.
	if e.previewTick != 0 {
		gioglib.SourceRemove(e.previewTick)
		e.previewTick = 0
	}
	e.renderPreview()
	return e
}

// newLinkTag is the underlined mark of a link to href, in the link colour.
func (e *descEditor) newLinkTag(href string) *gtk.TextTag {
	tag := gtk.NewTextTag("")
	glib.BaseObject(tag).SetObjectProperty("underline", pango.UnderlineSingle)
	if c := e.linkSwatch.Color(); c != nil {
		glib.BaseObject(tag).SetObjectProperty("foreground", c.String())
	}
	e.buffer.TagTable().Add(tag)
	e.links[key(tag)] = href
	e.linkTags = append(e.linkTags, tag)
	return tag
}

// recolourLinks gives every link mark the current link colour.
func (e *descEditor) recolourLinks() {
	c := e.linkSwatch.Color()
	if c == nil {
		return
	}
	for _, tag := range e.linkTags {
		glib.BaseObject(tag).SetObjectProperty("foreground", c.String())
	}
}

// setNarrow shows editor and preview one at a time (narrow) or side by
// side.
func (e *descEditor) setNarrow(on bool) {
	if on {
		e.layout.SetLayoutName("narrow")
	} else {
		e.layout.SetLayoutName("wide")
	}
	for _, w := range e.pvHead {
		gtk.BaseWidget(w).SetVisible(!on)
	}
}

// on returns a callback that runs fn with the editor while it exists.
func (e *descEditor) on(fn func(e *descEditor)) func() {
	ws := e.self
	return func() {
		if e := ws.Value(); e != nil {
			fn(e)
		}
	}
}

func (e *descEditor) newTag(name, prop string, value any) *gtk.TextTag {
	t := gtk.NewTextTag(name)
	glib.BaseObject(t).SetObjectProperty(prop, value)
	e.buffer.TagTable().Add(t)
	return t
}

func key(o any) uintptr { return glib.BaseObject(o.(glib.Objector)).Native() }

// button is a flat toolbar button; fallback is used when the icon theme
// lacks icon.
func (e *descEditor) button(icon, fallback, tooltip string, onClick func(e *descEditor)) *gtk.Button {
	b := gtk.NewButton()
	b.AddCSSClass("flat")
	b.SetChild(themedIcon(icon, fallback))
	b.SetTooltipText(tooltip)
	b.ConnectClicked(e.on(func(e *descEditor) {
		onClick(e)
		e.view.GrabFocus()
	}))
	return b
}

func themedIcon(names ...string) *gtk.Image {
	return gtk.NewImageFromGIcon(gio.NewThemedIconFromNames(names))
}

// styleToggle formats the selection, or what is typed next without one.
func (e *descEditor) styleToggle(icon, tooltip string, tag *gtk.TextTag, setTyping func(e *descEditor, on bool)) *gtk.ToggleButton {
	b := gtk.NewToggleButton()
	b.AddCSSClass("flat")
	b.SetIconName(icon)
	b.SetTooltipText(tooltip)
	self := weakref.New(b)
	b.ConnectToggled(e.on(func(e *descEditor) {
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
func (e *descEditor) syncButtons() {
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
func (e *descEditor) afterInsert(offset, n int) {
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
func (e *descEditor) lineBounds(line int) (*gtk.TextIter, *gtk.TextIter) {
	start, _ := e.buffer.IterAtLine(line)
	end := start.Copy()
	if !end.EndsLine() {
		end.ForwardToLineEnd()
	}
	return start, end
}

// lineTag is the line's heading or item tag (nil for a paragraph).
func (e *descEditor) lineTag(line int) *gtk.TextTag {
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
func (e *descEditor) lineText(line int) string {
	start, end := e.lineBounds(line)
	return strings.TrimSpace(strings.TrimPrefix(e.buffer.Text(start, end, true), bullet))
}

func (e *descEditor) applyLine(line int, tag *gtk.TextTag) {
	start, end := e.lineBounds(line)
	end.ForwardChar() // include the newline so the margin covers the line
	e.buffer.ApplyTag(tag, start, end)
}

// clearLine makes line a plain paragraph (removing a bullet).
func (e *descEditor) clearLine(line int) {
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

func (e *descEditor) makeItem(line int) {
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

func (e *descEditor) lineRange(line int) (*gtk.TextIter, *gtk.TextIter) {
	start, end := e.lineBounds(line)
	end.ForwardChar()
	return start, end
}

// toggleLines switches the selected lines (or the cursor's line) to tag,
// or back to paragraphs if they all have it.
func (e *descEditor) toggleLines(tag *gtk.TextTag) {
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
	e.schedulePreview()
}

func (e *descEditor) isImageLine(line int) bool {
	start, _ := e.lineBounds(line)
	return start.Paintable() != nil
}

// --- links ---------------------------------------------------------------

func (e *descEditor) linkButton() *gtk.MenuButton {
	entry := gtk.NewEntry()
	entry.SetPlaceholderText("https://")
	entry.SetWidthChars(30)
	apply := gtk.NewButtonWithLabel(i18n.Tr("Apply"))
	apply.AddCSSClass("suggested-action")
	remove := gtk.NewButtonWithLabel(i18n.Tr("Remove Link"))
	hint := gtk.NewLabel(i18n.Tr("Select the text to link first."))
	hint.AddCSSClass("dimmed")
	hint.AddCSSClass("caption")

	box := gtk.NewBox(gtk.OrientationVertical, 8)
	box.SetMarginTop(6)
	box.SetMarginBottom(6)
	box.SetMarginStart(6)
	box.SetMarginEnd(6)
	row := gtk.NewBox(gtk.OrientationHorizontal, 6)
	row.Append(entry)
	row.Append(apply)
	box.Append(row)
	box.Append(remove)
	box.Append(hint)

	pop := gtk.NewPopover()
	pop.SetChild(box)
	btn := gtk.NewMenuButton()
	btn.AddCSSClass("flat")
	btn.SetChild(themedIcon("insert-link-symbolic", "emblem-symbolic-link"))
	btn.SetTooltipText(i18n.Tr("Link"))
	btn.SetPopover(pop)

	popRef, entryRef := weakref.New(pop), weakref.New(entry)
	pop.ConnectShow(e.on(func(e *descEditor) {
		start, _, ok := e.buffer.SelectionBounds()
		apply.SetSensitive(ok)
		hint.SetVisible(!ok)
		entry.SetText("")
		remove.SetVisible(false)
		if ok {
			if href, tag := e.linkAt(start); tag != nil {
				entry.SetText(href)
				remove.SetVisible(true)
			}
		}
		entry.GrabFocus()
	}))
	setLink := func(e *descEditor, href string) {
		start, end, ok := e.buffer.SelectionBounds()
		if !ok {
			return
		}
		e.removeLinks(start, end)
		if href != "" {
			e.buffer.ApplyTag(e.newLinkTag(href), start, end)
		}
		popRef.Do(func(pop *gtk.Popover) { pop.Popdown() })
		e.schedulePreview()
	}
	apply.ConnectClicked(e.on(func(e *descEditor) {
		href := strings.TrimSpace(entry.Text())
		if href != "" && !strings.Contains(href, ":") {
			href = "https://" + href
		}
		if !richtext.SafeLink(href) {
			entry.AddCSSClass("error")
			return
		}
		setLink(e, href)
	}))
	entry.ConnectActivate(func() { apply.Activate() })
	entry.ConnectChanged(func() { entryRef.Do(func(entry *gtk.Entry) { entry.RemoveCSSClass("error") }) })
	remove.ConnectClicked(e.on(func(e *descEditor) { setLink(e, "") }))
	return btn
}

func (e *descEditor) linkAt(it *gtk.TextIter) (string, *gtk.TextTag) {
	for _, t := range it.Tags() {
		if href, ok := e.links[key(t)]; ok {
			return href, t
		}
	}
	return "", nil
}

func (e *descEditor) removeLinks(start, end *gtk.TextIter) {
	for k := range e.links {
		e.buffer.TagTable().ForEach(func(t *gtk.TextTag) {
			if key(t) == k {
				e.buffer.RemoveTag(t, start, end)
			}
		})
	}
}

// --- images ----------------------------------------------------------------

func (e *descEditor) pickImage() {
	gfileio.OpenImage(e.root, i18n.Tr("Insert Image"), func(file *gio.File) {
		budget := e.limit - len(e.HTML())
		e.status.SetText(i18n.Tr("Preparing image…"))
		ctx := gfileio.ForWidget(e.root)
		gfileio.Load(ctx, file, gfileio.MaxImageBytes, func(data []byte, err error) {
			if err != nil {
				slog.Info("description: image not read", "err", logerr.Cause(err))
				e.status.SetText(gfileio.Message(err))
				return
			}
			go func() {
				uri, err := chat.EncodeImage(data, budget)
				gioglib.IdleAdd(func() {
					if ctx.Err() != nil {
						return
					}
					e.status.SetText("")
					if err != nil {
						slog.Info("description: image not inserted", "err", logerr.Cause(err))
						e.status.SetText(i18n.Tr("The image does not fit into the description."))
						return
					}
					if data, ok := richtext.DecodeDataURI(uri); ok {
						e.insertImageAtCursor(data)
					}
				})
			}()
		})
	})
}

// insertImageAtCursor puts the image on its own line at the cursor.
func (e *descEditor) insertImageAtCursor(data []byte) {
	e.busy = true
	defer func() { e.busy = false }()
	it := e.buffer.IterAtMark(e.buffer.GetInsert())
	if !it.StartsLine() {
		it.ForwardToLineEnd()
		e.buffer.Insert(it, "\n")
	}
	if !e.insertImage(it, data) {
		e.status.SetText(i18n.Tr("This image could not be read."))
		return
	}
	if !it.EndsLine() || it.IsEnd() {
		e.buffer.Insert(it, "\n")
	}
	e.schedulePreview()
}

// insertImage inserts a scaled-down view of data at it (advancing it).
func (e *descEditor) insertImage(it *gtk.TextIter, data []byte) bool {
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
	if w, h := pb.Width(), pb.Height(); w > descImagePx {
		pb = pb.ScaleSimple(descImagePx, max(1, h*descImagePx/w), gdkpixbuf.InterpBilinear)
	}
	tex := gdk.NewTextureForPixbuf(pb) //nolint:staticcheck // no Go binding for glycin yet; GTK 4.24 still has it
	e.images[key(tex)] = data
	e.buffer.InsertPaintable(it, tex)
	return true
}

// --- model <-> buffer ------------------------------------------------------

func (e *descEditor) load(lines []descLine) {
	e.busy = true
	defer func() { e.busy = false }()
	for i, l := range lines {
		if i > 0 {
			e.buffer.Insert(e.buffer.EndIter(), "\n")
		}
		line := e.buffer.EndIter().Line()
		if l.Kind == lineImage {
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
		case lineHeading:
			e.applyLine(line, e.heading)
		case lineItem:
			e.makeItem(line)
		}
	}
	e.buffer.SetModified(false)
}

// lines reads the buffer back into the document model.
func (e *descEditor) lines() []descLine {
	var out []descLine
	for l := 0; l < e.buffer.LineCount(); l++ {
		start, end := e.lineBounds(l)
		line := descLine{}
		switch e.lineTag(l) {
		case e.heading:
			line.Kind = lineHeading
		case e.item:
			line.Kind = lineItem
		}
		var cur descRun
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
					out = append(out, descLine{Kind: lineImage, Image: data})
				}
				line = descLine{Kind: line.Kind}
				continue
			}
			if it.HasTag(e.bulletTag) {
				continue
			}
			href, _ := e.linkAt(it)
			r := descRun{Bold: it.HasTag(e.bold), Italic: it.HasTag(e.italic), Link: href}
			if r != (descRun{Bold: cur.Bold, Italic: cur.Italic, Link: cur.Link}) {
				flush()
				cur = r
			}
			text = append(text, rune(it.Char())) //nolint:gosec // a Unicode code point from GTK
		}
		flush()
		if len(line.Runs) > 0 || line.Kind == linePara && !e.isImageLine(l) {
			out = append(out, line)
		}
	}
	return trimLines(out)
}

// HTML is the edited description.
func (e *descEditor) HTML() string { return descriptionHTML(e.lines()) }

// Changed reports whether the user edited the description.
func (e *descEditor) Changed() bool { return e.buffer.Modified() }

func (e *descEditor) schedulePreview() {
	if e.previewTick != 0 {
		return
	}
	e.previewTick = gioglib.TimeoutAdd(previewDelayMs, func() bool {
		e.previewTick = 0
		e.renderPreview()
		return false
	})
}

func (e *descEditor) renderPreview() {
	for c := e.preview.FirstChild(); c != nil; c = e.preview.FirstChild() {
		e.preview.Remove(c)
	}
	html := e.HTML()
	if html == "" {
		empty := gtk.NewLabel(i18n.Tr("No description"))
		empty.AddCSSClass("dimmed")
		e.preview.Append(empty)
	} else {
		e.preview.Append(richtext.Build(richtext.Parse(html), richtext.Options{MaxImageWidth: 360, MaxImageHeight: 360}))
	}
	e.status.RemoveCSSClass("error")
	if n := len(html); n > e.limit {
		e.status.AddCSSClass("error")
		e.status.SetText(i18n.Tr("Too long for this server"))
	} else if e.status.Text() == i18n.Tr("Too long for this server") {
		e.status.SetText("")
	}
}

// TooLong reports whether the description exceeds the server's limit.
func (e *descEditor) TooLong() bool { return len(e.HTML()) > e.limit }
