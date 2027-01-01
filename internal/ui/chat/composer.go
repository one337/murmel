package chat

import (
	"fmt"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gdkpixbuf/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/imagerefusal"
	"github.com/one337/murmel/internal/ui/richedit"
	"github.com/one337/murmel/internal/ui/weakref"
)

// Sender sends chat messages. The connection controller implements it over the live gumble
// connection (User.Send / Channel.Send); a nil Sender means no connection.
type Sender interface {
	// SendText delivers message (HTML) to user privately, or to channel if
	// user is the zero value.
	SendText(channel bus.ChannelRef, user bus.UserRef, message string) error
}

// defaultMaxMessageLength is murmur's documented text-message default,
// used until the server's ServerConfig announces the real limit.
const defaultMaxMessageLength = 5000

// composerShare is the part of the window's height the text grows to before
// it scrolls: 1/composerShare.
const composerShare = 3

// thumbSize is the side of the square preview of an attached image, in
// pixels of the layout.
const thumbSize = 48

// counterShowFraction: the length counter appears once a message uses this
// share of the server's limit.
const counterShowFraction = 0.8

// composer is the message field: a full-width rounded frame with the text
// on top and a toolbar below - formatting on the left, send on the right.
// Enter sends, Shift+Enter inserts a line. The text is the editor all of
// Murmel's formatted texts share (internal/ui/richedit), with its context
// menu, shortcuts and undo history; the message is sent as Mumble HTML
// (format.go).
type composer struct {
	root    *gtk.Box
	frame   *gtk.Box
	hint    *gtk.Label
	ed      *richedit.Editor
	view    *gtk.TextView
	buffer  *gtk.TextBuffer
	counter *gtk.Label
	sendBtn *gtk.Button
	toolbar *gtk.Box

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
	// buttons are the buttons the user can hide, chosen their choice
	// (the chat-buttons setting).
	buttons map[FieldButton]*gtk.Widget
	chosen  map[string]bool
	// imageNote says what was changed to send the attached image.
	imageNote *gtk.Label
	// refusal says why an image was not attached.
	refusal *imagerefusal.Row
}

func newComposer() *composer {
	c := &composer{maxLen: defaultMaxMessageLength, imageLimit: defaultImageMessageLength, htmlAllowed: true}

	// Images do not stand in the text: they are attached above it.
	c.ed = richedit.New(0)
	c.ed.SetImageEntry(i18n.Tr("Attach Image…"), func() bool { return c.acceptsImages() && c.imageBtn.Sensitive() }, c.pickImage)
	c.view, c.buffer = c.ed.View(), c.ed.Buffer()
	c.ed.OnChange(c.update)
	c.ed.SetPastes(func(f *gdk.ContentFormats) bool { return offersFiles(f) || offersImage(f) })
	c.view.SetTopMargin(10)
	c.view.SetBottomMargin(4)
	c.view.SetLeftMargin(12)
	c.view.SetRightMargin(12)
	c.view.AddCSSClass("composer-view")
	// Screen readers get a short name and the keys as the description.
	c.view.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		[]coreglib.Value{*coreglib.NewValue(i18n.Tr("Message"))})
	c.describe()

	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool { return c.onKey(keyval, state) })
	c.view.AddController(keys)
	c.view.ConnectPasteClipboard(c.onPaste)

	// The entry grows with its content up to a part of the window, then
	// scrolls.
	scroll := gtk.NewScrolledWindow()
	scroll.SetChild(c.view)
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetPropagateNaturalHeight(true)
	limitHeight(scroll)
	scroll.SetHExpand(true)

	c.imageBtn = gtk.NewButtonFromIconName(ButtonIcon(ButtonImage))
	c.imageBtn.AddCSSClass("flat")
	c.imageBtn.SetTooltipText(i18n.Tr("Attach an image"))
	c.imageBtn.ConnectClicked(c.pickImage)

	// Emoji: the text view's own chooser, as on Ctrl+.: it opens at the
	// cursor and gives the focus back to the text when it closes.
	emojiBtn := gtk.NewButtonFromIconName(ButtonIcon(ButtonEmoji))
	emojiBtn.AddCSSClass("flat")
	emojiBtn.SetTooltipText(i18n.Tr("Insert emoji (Ctrl+.)"))
	emojiBtn.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyHasPopup},
		[]coreglib.Value{*coreglib.NewValue(true)})
	emojiBtn.ConnectClicked(c.ed.InsertEmoji)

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
		c.ed.Focus()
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
	c.counter.SetMarginStart(12)
	c.counter.SetMarginEnd(12)
	c.counter.SetMarginBottom(4)
	c.counter.SetVisible(false)

	c.sendBtn = gtk.NewButtonFromIconName("mail-send-symbolic")
	c.sendBtn.AddCSSClass("suggested-action")
	c.sendBtn.AddCSSClass("composer-send")
	c.sendBtn.SetTooltipText(i18n.Tr("Send message"))
	c.sendBtn.SetSensitive(false)
	c.sendBtn.ConnectClicked(func() { c.Submit() })

	spacer := gtk.NewBox(gtk.OrientationHorizontal, 0)
	spacer.SetHExpand(true)
	c.toolbar = gtk.NewBox(gtk.OrientationHorizontal, 2)
	c.toolbar.AddCSSClass("composer-toolbar")
	c.buttons = map[FieldButton]*gtk.Widget{}
	for i, b := range append(c.ed.FormatButtons(), emojiBtn, c.imageBtn, c.ed.TableButton()) {
		c.toolbar.Append(b)
		c.buttons[FieldButtons[i]] = gtk.BaseWidget(b)
	}
	c.showButtons()
	c.toolbar.Append(spacer)
	c.toolbar.Append(c.sendBtn)

	c.frame = gtk.NewBox(gtk.OrientationVertical, 0)
	c.frame.AddCSSClass("composer-frame")
	c.frame.Append(c.attachment)
	c.frame.Append(refusalBox)
	c.frame.Append(scroll)
	c.frame.Append(c.counter) // beside the buttons there is no room in a narrow window
	c.frame.Append(c.toolbar)
	c.addDropTargets(&c.frame.Widget)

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
	c.root.Append(c.ed.Swatch())

	// Clicking anywhere in the frame focuses the text.
	click := gtk.NewGestureClick()
	click.ConnectPressed(func(int, float64, float64) { c.ed.Focus() })
	scroll.AddController(click)
	return c
}

// onKey sends on Enter; the other keys are the editor's.
func (c *composer) onKey(keyval uint, state gdk.ModifierType) bool {
	if (keyval == gdk.KEY_Return || keyval == gdk.KEY_KP_Enter) && state&(gdk.ShiftMask|gdk.AltMask) == 0 {
		c.Submit()
		return true
	}
	return false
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
	c.ed.Focus()
}

// setImageNote shows beside the attached image what was changed to send
// it, for as long as it is attached; screen readers hear it once and get it
// as part of the field's description. "" removes the note.
func (c *composer) setImageNote(text string) {
	c.imageNote.SetText(text)
	c.imageNote.SetVisible(text != "")
	c.describe()
	if text != "" {
		imagerefusal.Announce(c.view, text)
	}
}

// refuse says above the text why an image was not attached, until the user
// closes it, attaches another image or sends; an image attached before
// stays. Screen readers hear it once and get it as part of the field's
// description.
func (c *composer) refuse(why string) {
	c.refusal.Show(why)
	c.describe()
	imagerefusal.Announce(c.view, c.refusal.Text())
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
	c.showButtons()
}

// SetButtons shows the buttons the user has chosen (the chat-buttons
// setting). What a hidden one does stays available from the keyboard and
// the context menu.
func (c *composer) SetButtons(stored map[string]bool) {
	c.chosen = stored
	c.showButtons()
}

// showButtons shows the chosen buttons the server has a use for.
func (c *composer) showButtons() {
	for b, w := range c.buttons {
		on := ButtonShown(c.chosen, b)
		switch b {
		case ButtonEmoji: // text like any other
		case ButtonImage:
			on = on && c.htmlAllowed && c.imageLimit > 0
		default:
			on = on && c.htmlAllowed
		}
		w.SetVisible(on)
	}
}

// SetHTMLAllowed hides formatting and images on servers without HTML.
func (c *composer) SetHTMLAllowed(on bool) {
	c.htmlAllowed = on
	c.ed.SetFormatting(on)
	c.showButtons()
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
	c.ed.SetEditable(on)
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
		d = i18n.Tr("Enter sends. Shift+Enter starts a new line, or a new item in a list; press it twice to end the list. Alt+Enter starts a new line within a list item.")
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
	c.ed.Load(nil) // the history goes with it: undo does not bring a sent message back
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
	lines := trimMessage(c.ed.Lines())
	html, plain = messageHTML(lines), richedit.PlainText(lines)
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

// limitHeight keeps the most scroll grows to at 1/composerShare of its
// window's height, also when that changes.
func limitHeight(scroll *gtk.ScrolledWindow) {
	ref := weakref.New(scroll)
	fit := func() {
		ref.Do(func(scroll *gtk.ScrolledWindow) {
			root := scroll.Root()
			if root == nil {
				return
			}
			if h := gtk.BaseWidget(root).Height() / composerShare; h > 0 && h != scroll.MaxContentHeight() {
				scroll.SetMaxContentHeight(h)
			}
		})
	}
	// The text says nothing when a table in it needs more height than it had
	// at first: it is asked again once more is in it than shows.
	coreglib.BaseObject(scroll.VAdjustment()).NotifyProperty("upper", func() {
		glib.IdleAdd(func() {
			ref.Do(func(scroll *gtk.ScrolledWindow) {
				if adj := scroll.VAdjustment(); adj.Upper() > adj.PageSize() && scroll.Height() < scroll.MaxContentHeight() {
					gtk.BaseWidget(scroll.Child()).QueueResize()
				}
			})
		})
	})
	var surface gdk.Surfacer
	var layout coreglib.SignalHandle
	scroll.ConnectRealize(func() {
		ref.Do(func(scroll *gtk.ScrolledWindow) {
			surface = scroll.Native().Surface()
			// Not while GTK is giving out the space.
			layout = gdk.BaseSurface(surface).ConnectLayout(func(int, int) { glib.IdleAdd(fit) })
		})
	})
	scroll.ConnectUnrealize(func() {
		if surface != nil {
			coreglib.BaseObject(surface).HandlerDisconnect(layout)
			surface = nil
		}
	})
}
