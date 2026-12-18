package chat

import (
	"fmt"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gdkpixbuf/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/imagerefusal"
)

// Sender sends chat messages. The connection controller implements it over the live gumble
// connection (User.Send / Channel.Send); a nil Sender means no connection.
type Sender interface {
	// SendText delivers message (HTML). session != 0 addresses that user
	// privately; otherwise channelID addresses a channel.
	SendText(channelID, session uint32, message string) error
}

// defaultMaxMessageLength is murmur's documented text-message default,
// used until the server's ServerConfig announces the real limit.
const defaultMaxMessageLength = 5000

// composerMaxHeightPx caps the composer's growth before it scrolls.
const composerMaxHeightPx = 160

// thumbSize is the side of the square preview of an attached image, in
// pixels of the layout.
const thumbSize = 48

// counterShowFraction: the length counter appears once a message uses this
// share of the server's limit.
const counterShowFraction = 0.8

// composer is the message field: a full-width rounded frame with the text
// on top and a toolbar below — formatting on the left, send on the right.
// Enter sends, Shift+Enter inserts a line, Ctrl+B / Ctrl+I toggle bold and
// italic. The message is sent as Mumble HTML (<b>, <i>, <br>).
type composer struct {
	root    *gtk.Box
	frame   *gtk.Box
	hint    *gtk.Label
	view    *gtk.TextView
	buffer  *gtk.TextBuffer
	counter *gtk.Label
	sendBtn *gtk.Button
	toolbar *gtk.Box

	boldTag, italicTag *gtk.TextTag
	boldBtn, italicBtn *gtk.ToggleButton
	// typing is the formatting applied to newly typed text.
	typing struct{ bold, italic bool }
	// pending is the insertion awaiting the typing formatting (inserted
	// text only exists in the buffer once "changed" fires).
	pending struct {
		active bool
		offset int
		n      int
	}
	syncing bool

	maxLen     int
	imageLimit int
	// htmlAllowed: the server takes formatting and images.
	htmlAllowed bool
	// shown counts the messages shown in the counter slot.
	shown uint
	send  func(htmlText, plain string)

	// Attached image (data: URI) and its preview strip.
	// locked is why the field is off, shown in a line above it; "" when on.
	locked string

	image      string
	attachment *gtk.Box
	thumb      *gtk.Image
	imageBtn   *gtk.Button
	// imageNote says what was changed to send the attached image.
	imageNote *gtk.Label
	// refusal says why an image was not attached.
	refusal *imagerefusal.Row
}

func newComposer() *composer {
	c := &composer{maxLen: defaultMaxMessageLength, imageLimit: defaultImageMessageLength, htmlAllowed: true}

	c.buffer = gtk.NewTextBuffer(nil)
	c.boldTag = gtk.NewTextTag("bold")
	coreglib.BaseObject(c.boldTag).SetObjectProperty("weight", 700)
	c.italicTag = gtk.NewTextTag("italic")
	coreglib.BaseObject(c.italicTag).SetObjectProperty("style", pango.StyleItalic)
	c.buffer.TagTable().Add(c.boldTag)
	c.buffer.TagTable().Add(c.italicTag)
	c.buffer.ConnectInsertText(func(at *gtk.TextIter, text string, _ int) {
		c.pending.active = true
		c.pending.offset = at.Offset()
		c.pending.n = len([]rune(text))
	})
	c.buffer.ConnectChanged(func() {
		if c.pending.active {
			c.pending.active = false
			c.applyTyping(c.pending.offset, c.pending.offset+c.pending.n)
		}
		c.update()
	})

	c.view = gtk.NewTextViewWithBuffer(c.buffer)
	c.view.SetWrapMode(gtk.WrapWordChar)
	c.view.SetAcceptsTab(false)
	c.view.SetTopMargin(10)
	c.view.SetBottomMargin(4)
	c.view.SetLeftMargin(12)
	c.view.SetRightMargin(12)
	c.view.AddCSSClass("composer-view")
	c.view.SetTooltipText(i18n.Tr("Message — Enter sends, Shift+Enter adds a line, Ctrl+B / Ctrl+I format"))
	// Screen readers get a short name and the keys as the description
	// (without a name of its own, GTK names the field after its tooltip).
	c.view.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		[]coreglib.Value{*coreglib.NewValue(i18n.Tr("Message"))})
	c.describe()

	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool { return c.onKey(keyval, state) })
	c.view.AddController(keys)
	c.view.ConnectPasteClipboard(c.onPaste)

	// The entry grows with its content up to a few lines, then scrolls.
	scroll := gtk.NewScrolledWindow()
	scroll.SetChild(c.view)
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetPropagateNaturalHeight(true)
	scroll.SetMaxContentHeight(composerMaxHeightPx)
	scroll.SetHExpand(true)

	c.boldBtn = c.formatToggle("format-text-bold-symbolic", i18n.Tr("Bold (Ctrl+B)"), c.boldTag, func(on bool) { c.typing.bold = on })
	c.italicBtn = c.formatToggle("format-text-italic-symbolic", i18n.Tr("Italic (Ctrl+I)"), c.italicTag, func(on bool) { c.typing.italic = on })
	c.boldBtn.AddCSSClass("flat")
	c.italicBtn.AddCSSClass("flat")

	c.imageBtn = gtk.NewButtonFromIconName("insert-image-symbolic")
	c.imageBtn.AddCSSClass("flat")
	c.imageBtn.SetTooltipText(i18n.Tr("Attach an image"))
	c.imageBtn.ConnectClicked(c.pickImage)

	// Emoji: the text view's own chooser, as on Ctrl+.: it opens at the
	// cursor and gives the focus back to the text when it closes.
	emojiBtn := gtk.NewButtonFromIconName("face-smile-symbolic")
	emojiBtn.AddCSSClass("flat")
	emojiBtn.SetTooltipText(i18n.Tr("Insert emoji (Ctrl+.)"))
	emojiBtn.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyHasPopup},
		[]coreglib.Value{*coreglib.NewValue(true)})
	emojiBtn.ConnectClicked(func() { c.view.ActivateAction("misc.insert-emoji", nil) })

	// Attachment preview above the text: a thumbnail (a fixed size, whatever
	// the image's own), the note beside it and a remove button at the end.
	c.thumb = gtk.NewImage()
	c.thumb.SetPixelSize(thumbSize)
	c.thumb.SetVAlign(gtk.AlignCenter)
	c.thumb.SetOverflow(gtk.OverflowHidden)
	c.thumb.AddCSSClass("composer-thumb")
	removeBtn := gtk.NewButtonFromIconName("window-close-symbolic")
	removeBtn.AddCSSClass("flat")
	removeBtn.SetTooltipText(i18n.Tr("Remove image"))
	removeBtn.SetHExpand(true)
	removeBtn.SetHAlign(gtk.AlignEnd)
	removeBtn.SetVAlign(gtk.AlignCenter)
	removeBtn.ConnectClicked(func() { c.setImage("", nil) })
	c.attachment = gtk.NewBox(gtk.OrientationHorizontal, 6)
	c.attachment.AddCSSClass("composer-attachment")
	c.attachment.Append(c.thumb)
	c.imageNote = gtk.NewLabel("")
	c.imageNote.AddCSSClass("caption")
	c.imageNote.AddCSSClass("dimmed")
	c.imageNote.SetWrap(true)
	c.imageNote.SetWrapMode(pango.WrapWordChar)
	c.imageNote.SetXAlign(0)
	c.imageNote.SetHExpand(true)
	c.imageNote.SetMarginStart(6)
	c.imageNote.SetVisible(false)
	c.attachment.Append(c.imageNote)
	c.attachment.Append(removeBtn)
	c.attachment.SetVisible(false)

	// TRANSLATORS: Heading of the row above the message field; below it stands why.
	c.refusal = imagerefusal.New(i18n.Tr("Image not attached"), func() {
		c.describe()
		c.view.GrabFocus()
	})
	refusalBox := gtk.NewBox(gtk.OrientationVertical, 0)
	refusalBox.AddCSSClass("composer-refusal")
	refusalBox.Append(c.refusal.Widget())

	c.counter = gtk.NewLabel("")
	// A note wraps instead of making the window wider.
	c.counter.SetWrap(true)
	c.counter.SetWrapMode(pango.WrapWordChar)
	c.counter.SetJustify(gtk.JustifyRight)
	c.counter.SetXAlign(1)
	c.counter.AddCSSClass("caption")
	c.counter.AddCSSClass("dimmed")
	c.counter.AddCSSClass("numeric")
	c.counter.SetVisible(false)

	c.sendBtn = gtk.NewButtonFromIconName("mail-send-symbolic")
	c.sendBtn.AddCSSClass("suggested-action")
	c.sendBtn.AddCSSClass("composer-send")
	c.sendBtn.SetTooltipText(i18n.Tr("Send message"))
	c.sendBtn.SetSensitive(false)
	c.sendBtn.ConnectClicked(func() { c.Submit() })

	spacer := gtk.NewBox(gtk.OrientationHorizontal, 0)
	spacer.SetHExpand(true)
	c.toolbar = gtk.NewBox(gtk.OrientationHorizontal, 6)
	c.toolbar.AddCSSClass("composer-toolbar")
	c.toolbar.Append(c.boldBtn)
	c.toolbar.Append(c.italicBtn)
	c.toolbar.Append(emojiBtn)
	c.toolbar.Append(c.imageBtn)
	c.toolbar.Append(spacer)
	c.toolbar.Append(c.counter)
	c.toolbar.Append(c.sendBtn)

	c.frame = gtk.NewBox(gtk.OrientationVertical, 0)
	c.frame.AddCSSClass("composer-frame")
	c.frame.Append(c.attachment)
	c.frame.Append(refusalBox)
	c.frame.Append(scroll)
	c.frame.Append(c.toolbar)
	c.frame.AddController(c.newDropTarget())

	// Why the field is locked, right above it.
	c.hint = gtk.NewLabel("")
	c.hint.SetWrap(true)
	c.hint.SetWrapMode(pango.WrapWordChar)
	c.hint.SetXAlign(0)
	c.hint.SetMarginStart(20)
	c.hint.SetMarginEnd(20)
	c.hint.SetMarginTop(6)
	c.hint.SetMarginBottom(6)
	c.hint.SetVisible(false)

	c.root = gtk.NewBox(gtk.OrientationVertical, 0)
	c.root.Append(c.hint)
	c.root.Append(c.frame)

	// Clicking anywhere in the frame focuses the text.
	click := gtk.NewGestureClick()
	click.ConnectPressed(func(int, float64, float64) { c.view.GrabFocus() })
	scroll.AddController(click)
	return c
}

// onKey handles the keys of the message field: Enter sends, Ctrl+B and
// Ctrl+I toggle the formatting.
func (c *composer) onKey(keyval uint, state gdk.ModifierType) bool {
	switch {
	case (keyval == gdk.KEY_Return || keyval == gdk.KEY_KP_Enter) && state&gdk.ShiftMask == 0:
		c.Submit()
		return true
	case state&gdk.ControlMask != 0 && (keyval == gdk.KEY_b || keyval == gdk.KEY_B):
		c.boldBtn.SetActive(!c.boldBtn.Active())
		return true
	case state&gdk.ControlMask != 0 && (keyval == gdk.KEY_i || keyval == gdk.KEY_I):
		c.italicBtn.SetActive(!c.italicBtn.Active())
		return true
	}
	return false
}

// formatToggle builds a bold/italic toggle: with a selection it formats
// the selection, without one it sets the formatting for what is typed next.
func (c *composer) formatToggle(icon, tooltip string, tag *gtk.TextTag, setTyping func(bool)) *gtk.ToggleButton {
	btn := gtk.NewToggleButton()
	btn.SetIconName(icon)
	btn.SetTooltipText(tooltip)
	btn.ConnectToggled(func() {
		if c.syncing {
			return
		}
		on := btn.Active()
		setTyping(on)
		if start, end, ok := c.buffer.SelectionBounds(); ok {
			if on {
				c.buffer.ApplyTag(tag, start, end)
			} else {
				c.buffer.RemoveTag(tag, start, end)
			}
		}
		c.view.GrabFocus()
	})
	return btn
}

// applyTyping formats the just inserted characters [from, to).
func (c *composer) applyTyping(from, to int) {
	start := c.buffer.IterAtOffset(from)
	end := c.buffer.IterAtOffset(to)
	if c.typing.bold {
		c.buffer.ApplyTag(c.boldTag, start, end)
	} else {
		c.buffer.RemoveTag(c.boldTag, start, end)
	}
	if c.typing.italic {
		c.buffer.ApplyTag(c.italicTag, start, end)
	} else {
		c.buffer.RemoveTag(c.italicTag, start, end)
	}
}

// setImage attaches an image data: URI with its preview ("" and nil
// remove it), without a note.
func (c *composer) setImage(uri string, thumb *gdkpixbuf.Pixbuf) {
	c.image = uri
	c.attachment.SetVisible(uri != "")
	c.setImageNote("")
	if thumb != nil {
		format := gdk.MemoryR8G8B8
		if thumb.HasAlpha() {
			format = gdk.MemoryR8G8B8A8
		}
		c.thumb.SetFromPaintable(gdk.NewMemoryTexture(thumb.Width(), thumb.Height(), format,
			thumb.ReadPixelBytes(), uint(thumb.Rowstride())))
	} else {
		c.thumb.Clear()
	}
	c.update()
	c.view.GrabFocus()
}

// setImageNote shows beside the attached image what was changed to send
// it, for as long as it is attached; screen readers hear it once and get it
// as part of the field's description. "" removes the note.
func (c *composer) setImageNote(text string) {
	c.imageNote.SetText(text)
	c.imageNote.SetVisible(text != "")
	c.describe()
	if text != "" {
		announce(c.view, text)
	}
}

// announce asks screen readers to say msg. Without an accessibility bus
// GTK falls back to a context that cannot announce and crashes when asked
// to (GTK 4.24), so it is only asked where a screen reader can listen.
func announce(w *gtk.TextView, msg string) {
	ctx := w.AtContext()
	if ctx == nil || coreglib.BaseObject(ctx).Type().Name() == "GtkTestATContext" {
		return
	}
	w.Announce(msg, gtk.AccessibleAnnouncementPriorityMedium)
}

// refuse says above the text why an image was not attached, until the user
// closes it, attaches another image or sends; an image attached before
// stays. Screen readers hear it once and get it as part of the field's
// description.
func (c *composer) refuse(why string) {
	c.refusal.Show(why)
	c.describe()
	announce(c.view, c.refusal.Text())
}

// showNote shows a note in the counter slot for 5 s; a later one gets its
// own 5 s.
func (c *composer) showNote(text string) {
	c.counter.SetText(text)
	c.counter.RemoveCSSClass("error")
	c.counter.SetVisible(true)
	c.shown++
	shown := c.shown
	glib.TimeoutSecondsAdd(5, func() bool {
		if shown == c.shown {
			c.update()
		}
		return false
	})
}

// SetImageLimit applies the server's limit for messages with images
// (0 disables attaching images).
func (c *composer) SetImageLimit(n int) {
	c.imageLimit = n
	c.imageBtn.SetVisible(n > 0)
}

// SetHTMLAllowed hides formatting and images on servers without HTML.
func (c *composer) SetHTMLAllowed(on bool) {
	c.htmlAllowed = on
	c.boldBtn.SetVisible(on)
	c.italicBtn.SetVisible(on)
	c.imageBtn.SetVisible(on && c.imageLimit > 0)
}

// SetSend installs the submit handler: html is the message to send, plain
// its text for local display.
func (c *composer) SetSend(f func(html, plain string)) { c.send = f }

// SetLocked locks the field where no message can be sent (the server
// would refuse it, or the recipient is offline), with the reason shown
// above it and given as the field's description instead of the keys;
// "" unlocks it.
func (c *composer) SetLocked(reason string) {
	c.locked = reason
	on := reason == ""
	c.view.SetEditable(on)
	c.view.SetCursorVisible(on)
	c.toolbar.SetSensitive(on)
	c.hint.SetText(c.locked)
	c.hint.SetVisible(c.locked != "")
	c.describe()
	c.update()
}

// describe gives screen readers the reason the field is locked, or else
// the keys it takes, the note on the attached image and why another was not
// attached.
func (c *composer) describe() {
	d := c.locked
	if d == "" {
		d = i18n.Tr("Enter sends, Shift+Enter adds a line, Ctrl+B / Ctrl+I format")
		if c.imageNote != nil && c.imageNote.Text() != "" {
			d += "\n" + c.imageNote.Text()
		}
		if c.refusal != nil && c.refusal.Text() != "" {
			d += "\n" + c.refusal.Text()
		}
	}
	c.view.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription},
		[]coreglib.Value{*coreglib.NewValue(d)})
}

// SetMaxMessageLength applies the server-announced cap.
func (c *composer) SetMaxMessageLength(n int) {
	if n <= 0 {
		n = defaultMaxMessageLength
	}
	c.maxLen = n
	c.update()
}

// Submit sends the message and clears the field when it is non-empty and
// within the server's limit.
func (c *composer) Submit() {
	html, plain := c.message()
	if !c.sendable(html, plain) || c.send == nil {
		return
	}
	c.send(html, plain)
	c.buffer.SetText("")
	c.refusal.Hide()
	c.setImage("", nil)
}

// sendable reports whether the message has content and fits the limit
// that applies (the image limit when an image is attached).
func (c *composer) sendable(html, plain string) bool {
	if plain == "" || !c.view.Editable() {
		return false
	}
	if c.image != "" {
		return len(html) <= c.imageLimit
	}
	return len([]rune(html)) <= c.maxLen
}

// message returns the field as Mumble HTML and as plain text.
func (c *composer) message() (html, plain string) {
	var spans []span
	it := c.buffer.StartIter()
	cur := span{}
	var text []rune
	flush := func() {
		if len(text) > 0 {
			cur.text = string(text)
			spans = append(spans, cur)
			text = text[:0]
		}
	}
	for !it.IsEnd() {
		b, i := it.HasTag(c.boldTag), it.HasTag(c.italicTag)
		if b != cur.bold || i != cur.italic {
			flush()
			cur = span{bold: b, italic: i}
		}
		text = append(text, rune(it.Char())) //nolint:gosec // a Unicode code point from GTK
		it.ForwardChar()
	}
	flush()
	spans = trimSpans(spans)
	for _, s := range spans {
		plain += s.text
	}
	html = spansToHTML(spans)
	if c.image != "" {
		if html != "" {
			html += "<br/>"
		}
		// Self-closing: the server checks image messages as XML.
		html += `<img src="` + c.image + `"/>`
		if plain == "" {
			plain = i18n.Tr("[image]")
		}
	}
	return html, plain
}

// update refreshes the send button and the length counter.
func (c *composer) update() {
	html, plain := c.message()
	c.sendBtn.SetSensitive(c.sendable(html, plain))
	if c.image != "" {
		// The text counter does not apply to image messages.
		c.counter.SetVisible(false)
		return
	}
	n := len([]rune(html))
	c.counter.SetVisible(float64(n) >= counterShowFraction*float64(c.maxLen))
	c.counter.SetText(counterText(n, c.maxLen))
	if n > c.maxLen {
		c.counter.AddCSSClass("error")
	} else {
		c.counter.RemoveCSSClass("error")
	}
}

func counterText(n, max int) string {
	return fmt.Sprintf("%d / %d", n, max)
}
