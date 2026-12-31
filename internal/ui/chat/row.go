package chat

import (
	"fmt"
	"slices"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/clock"
	"github.com/one337/murmel/internal/ui/richedit"
	"github.com/one337/murmel/internal/ui/richtext"
)

// rowKind distinguishes message rows from system rows (errors, notices).
type rowKind uint8

const (
	rowMessage rowKind = iota
	rowPrivate
	rowError
	rowNotice
	// rowServer is a message from the server itself (welcome text, notices
	// sent with no user as sender).
	rowServer
	// rowLog is an event line (user joined, muted, …): small and faded.
	rowLog
)

// rowStyle is the content of one scrollback entry, kept so the row can be
// built anew in another look. A message with HTML is rendered from its
// parsed blocks (see the package comment); every other text is set with
// SetText.
type rowStyle struct {
	kind    rowKind
	sender  string
	at      time.Time
	content string
	// blocks, when set, are the message's Mumble HTML as richtext parsed
	// it (once, when the message arrived): rendered with formatting and
	// embedded images instead of content.
	blocks []richtext.Block
	// excerpt finds a selection in the message (richtext.Options.Excerpt).
	excerpt func(skip int, text string) (rich, plain string)
	// session is the sender's session when the message came (0: none or
	// unknown); own marks one's own messages.
	session uint32
	own     bool
	// silent marks the line that says one may not speak here.
	silent bool
}

// chatRow is one scrollback entry: its content and the row built from
// it. The time is written anew when the clock format changes
// (refreshTime), as is the row's name for screen readers (messages only).
type chatRow struct {
	row *gtk.ListBoxRow
	st  rowStyle
	// setTime shows the time, formatted.
	setTime func(at string)
	// group shows a bubble as the first and/or last of messages in a row
	// from one sender; narrow sets the space a bubble leaves to the other
	// side. Both nil in the classic look and for other rows.
	group  func(first, last bool)
	narrow func(narrow bool)
	// avatar is the sender's avatar beside a bubble (nil: none).
	avatar *adw.Avatar
	// texts are the message's text labels, selectable what of them can be
	// selected in one go (see setTextMode).
	texts      []*gtk.Label
	selectable []richtext.Selectable
}

// setTextMode makes the message's text selectable, and so a focus stop
// for the keyboard, or not. Not selectable, the text is no stop of its
// own, only its links are: GTK reaches a selectable label's links only
// while nothing in it is selected, and it selects all of it on focus.
func (r *chatRow) setTextMode(on bool) {
	for _, t := range r.selectable {
		t.SetSelectable(on)
	}
}

// selected reports whether some of the message's text is selected.
func (r *chatRow) selected() bool {
	return slices.ContainsFunc(r.selectable, richtext.HasSelection)
}

func (r *chatRow) refreshTime() {
	r.setTime(clock.Time(r.st.at))
	r.name()
}

// name gives a message row its name for screen readers, sender and time;
// the text follows as the row's content. Screen readers skip the visible
// sender and time (shownOnly), so that nothing is read twice and a
// message reads the same in every layout.
func (r *chatRow) name() {
	if r.st.sender == "" || r.st.kind == rowLog || r.st.kind == rowError {
		return
	}
	r.row.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		[]coreglib.Value{*coreglib.NewValue(rowName(r.st.sender, clock.Time(r.st.at)))})
}

// rowName is "sender, time".
func rowName(sender, at string) string {
	// TRANSLATORS: What screen readers say for a chat message before its text: sender and time.
	return fmt.Sprintf(i18n.Tr("%s, %s"), sender, at)
}

// shownOnly is a label screen readers skip (it is part of its row's
// name). The role can only be given when the label is created, hence the
// builder.
func shownOnly(text string) *gtk.Label {
	b := gtk.NewBuilderFromString(`<interface><object class="GtkLabel" id="label">
<property name="accessible-role">presentation</property></object></interface>`)
	l := b.GetObject("label").Cast().(*gtk.Label)
	l.SetText(text)
	return l
}

// Displayed image bounds inside chat rows.
const (
	chatImageMaxWidth  = 360
	chatImageMaxHeight = 280
)

// classicAvatarPx is the avatar beside a message in the classic look.
const classicAvatarPx = 32

// newRow builds one ListBoxRow. The sender label shows the theme's accent
// color through the accent style class, so it follows a change of the
// accent color or the light/dark style; its text is set as plain text
// (never markup) so a name like "<b>evil</b>" can never be interpreted.
// A message from a person has their avatar beside it unless o asks for
// names only.
func newRow(st rowStyle, o senderOpts) *chatRow {
	if st.kind == rowLog || st.kind == rowError {
		return newLogRow(st)
	}
	sender := shownOnly(st.sender)
	sender.AddCSSClass("heading")
	sender.AddCSSClass("accent")

	stamp := shownOnly(clock.Time(st.at))
	stamp.AddCSSClass("caption")
	stamp.AddCSSClass("dimmed")

	header := gtk.NewBox(gtk.OrientationHorizontal, 6)
	header.Append(sender)
	header.Append(stamp)

	if st.kind == rowPrivate {
		tag := gtk.NewLabel(i18n.Tr("private"))
		tag.AddCSSClass("caption")
		tagBox := gtk.NewBox(gtk.OrientationHorizontal, 0)
		tagBox.SetHExpand(true)
		tagBox.SetHAlign(gtk.AlignEnd)
		tagBox.Append(tag)
		header.Append(tagBox)
	} else {
		spacer := gtk.NewBox(gtk.OrientationHorizontal, 0)
		spacer.SetHExpand(true)
		header.Append(spacer)
	}

	body := gtk.NewBox(gtk.OrientationVertical, 2)
	body.Append(header)
	var texts []*gtk.Label
	var selectable []richtext.Selectable
	if len(st.blocks) > 0 {
		var content *gtk.Box
		content, texts, selectable = richtext.BuildText(st.blocks, richtext.Options{
			MaxImageWidth: chatImageMaxWidth, MaxImageHeight: chatImageMaxHeight,
			CopyTable: richedit.CleanTable, Excerpt: st.excerpt, From: st.sender, At: st.at})
		body.Append(content)
	} else {
		content := gtk.NewLabel(st.content)
		content.SetWrap(true)
		content.SetWrapMode(pango.WrapWordChar)
		content.SetXAlign(0.0)
		texts, selectable = []*gtk.Label{content}, []richtext.Selectable{content}
		body.Append(content)
	}

	box := gtk.NewBox(gtk.OrientationVertical, 0)
	if class := rowCSSClass(st.kind); class != "" {
		box.AddCSSClass(class)
	}
	line := gtk.NewBox(gtk.OrientationHorizontal, 8)
	line.SetMarginStart(6)
	line.SetMarginEnd(6)
	line.SetMarginTop(4)
	line.SetMarginBottom(4)
	var avatar *adw.Avatar
	if !o.namesOnly && (st.kind == rowMessage || st.kind == rowPrivate) {
		avatar = o.newSenderAvatar(st, classicAvatarPx)
		line.Append(avatar)
	}
	body.SetHExpand(true)
	line.Append(body)
	box.Append(line)

	row := gtk.NewListBoxRow()
	row.SetChild(box)
	row.SetActivatable(false)
	row.SetSelectable(false)
	r := &chatRow{row: row, st: st, setTime: stamp.SetText, avatar: avatar, texts: texts, selectable: selectable}
	r.name()
	return r
}

// rowCSSClass maps row kinds to built-in style classes: errors carry the
// destructive color, notices the dim style. Message rows stay unclassed -
// the sender's accent style class provides the only color.
func rowCSSClass(k rowKind) string {
	switch k {
	case rowError:
		return "error"
	case rowNotice:
		return "dimmed"
	case rowServer:
		return "server-message"
	default:
		return ""
	}
}

// errorRowText formats an inline send-failure row.
func errorRowText(reason string) string {
	if reason == "" {
		return i18n.Tr("Message not delivered.")
	}
	return fmt.Sprintf(i18n.Tr("Message not delivered: %s"), reason)
}

// newLogRow is a single faded line: time and event text. An error is the
// same line in the error color, not faded.
func newLogRow(st rowStyle) *chatRow {
	stamp := gtk.NewLabel(clock.Time(st.at))
	stamp.AddCSSClass("numeric")
	text := gtk.NewLabel(st.content)
	text.SetWrap(true)
	text.SetWrapMode(pango.WrapWordChar)
	text.SetXAlign(0)
	text.SetHExpand(true)
	box := gtk.NewBox(gtk.OrientationHorizontal, 8)
	box.AddCSSClass("log-line")
	if class := rowCSSClass(st.kind); class != "" {
		box.AddCSSClass(class)
	}
	box.SetMarginStart(6)
	box.SetMarginEnd(6)
	box.SetMarginTop(1)
	box.SetMarginBottom(1)
	box.Append(stamp)
	box.Append(text)
	row := gtk.NewListBoxRow()
	row.SetChild(box)
	row.SetActivatable(false)
	row.SetSelectable(false)
	return &chatRow{row: row, st: st, setTime: stamp.SetText}
}
