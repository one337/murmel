package richedit

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/ui/richtext"
	"github.com/one337/murmel/internal/ui/weakref"
)

var (
	// scheme is the start of an address with a scheme ("https:").
	scheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
	// hostPort is a host with a port and no scheme ("example.org:443"),
	// which a URL parser reads as the scheme "example.org".
	hostPort = regexp.MustCompile(`^[^/:@\s]+:[0-9]+(?:[/?#]|$)`)
	// mailbox is an e-mail address without a scheme and without a path.
	mailbox = regexp.MustCompile(`^[^@\s/:?#]+@[^@\s/:?#]+\.[^@\s/:?#]+$`)
)

// linkAddress is the address a typed one is inserted as: without spaces
// at its ends; without a scheme, an e-mail address gets mailto: and any
// other address https://.
func linkAddress(typed string) string {
	s := strings.TrimSpace(typed)
	switch {
	case s == "":
		return ""
	case scheme.MatchString(s) && !hostPort.MatchString(s):
		return s
	case mailbox.MatchString(s):
		return "mailto:" + s
	default:
		return "https://" + s
	}
}

// linkHint is the line below the address field for a typed address, and
// whether it is an error (the address cannot be inserted).
func linkHint(typed string, fromClipboard bool) (string, bool) {
	href := linkAddress(typed)
	switch {
	case href == "":
		return "", false
	case !richtext.SafeLink(href):
		// TRANSLATORS: Error below the address field of the link dialog
		// in the description editor.
		return i18n.Tr("Murmel cannot open this kind of address. Allowed: http, https, mumble, mailto, steam."), true
	case href != strings.TrimSpace(typed):
		// TRANSLATORS: Below the address field of the link dialog; %s is
		// the address as it will be inserted ("https://example.org").
		return fmt.Sprintf(i18n.Tr("Will be inserted as %s"), href), false
	case richtext.AsksFirst(href):
		return i18n.Tr("Opens another app – Murmel asks before opening it."), false
	case fromClipboard:
		// TRANSLATORS: Below the address field of the link dialog: the
		// address was filled in from the clipboard.
		return i18n.Tr("From the clipboard"), false
	}
	return "", false
}

// linkTarget is what the link dialog changes: a stretch of text between
// two marks, or none (the dialog inserts new text at the cursor).
type linkTarget struct {
	start, end *gtk.TextMark
}

// openLinkDialog asks for the address of a link (and, with nothing
// selected and no link at the cursor, its text) and sets it: on the
// selection, on the link at the cursor, or as new text at the cursor.
func (e *Editor) openLinkDialog() {
	if !e.editable() {
		return
	}
	href, tag := e.linkUnder()
	var target *linkTarget
	if start, end, ok := e.buffer.SelectionBounds(); ok {
		target = &linkTarget{e.buffer.CreateMark("", start, true), e.buffer.CreateMark("", end, false)}
	} else if tag != nil {
		start, end := e.tagRange(tag)
		target = &linkTarget{e.buffer.CreateMark("", start, true), e.buffer.CreateMark("", end, false)}
	}
	edit := tag != nil

	heading, ok := i18n.Tr("Insert Link"), i18n.Tr("_Insert")
	if edit {
		heading, ok = i18n.Tr("Edit Link"), i18n.Tr("_Save")
	}
	d := adw.NewAlertDialog(heading, "")
	d.AddResponse("cancel", i18n.Tr("_Cancel"))
	d.AddResponse("ok", ok)
	d.SetResponseAppearance("ok", adw.ResponseSuggested)
	d.SetDefaultResponse("ok")
	d.SetCloseResponse("cancel")

	group := adw.NewPreferencesGroup()
	var text *adw.EntryRow
	if target == nil {
		text = adw.NewEntryRow()
		text.SetTitle(i18n.Tr("Link Text"))
		text.SetActivatesDefault(true)
		group.Add(text)
	}
	addr := adw.NewEntryRow()
	addr.SetTitle(i18n.Tr("Address"))
	addr.SetInputPurpose(gtk.InputPurposeURL)
	addr.SetActivatesDefault(true)
	addr.SetText(href)
	group.Add(addr)
	hint := gtk.NewLabel("")
	hint.AddCSSClass("caption")
	hint.SetXAlign(0)
	// The dialog keeps its width: the hint wraps at the width the fields
	// give it instead of asking for the width of its text (wide windows
	// would widen the dialog for a long error).
	hint.SetWrap(true)
	hint.SetMaxWidthChars(1)
	hint.SetHExpand(true)
	hint.SetVisible(false)
	box := gtk.NewBox(gtk.OrientationVertical, 6)
	box.Append(group)
	box.Append(hint)
	d.SetExtraChild(box)

	ws := e.self
	addrRef, hintRef := weakref.New(addr), weakref.New(hint)
	// textOf is the link text typed so far; ok is false without the field.
	textOf := func() (string, bool) { return "", false }
	if text != nil {
		textRef := weakref.New(text)
		textOf = func() (s string, ok bool) {
			textRef.Do(func(text *adw.EntryRow) { s, ok = text.Text(), true })
			return s, ok
		}
	}
	dref := weakref.New(d)
	fromClipboard, typed := false, false
	update := func() {
		addrRef.Do(func(addr *adw.EntryRow) {
			msg, bad := linkHint(addr.Text(), fromClipboard)
			hintRef.Do(func(hint *gtk.Label) {
				hint.SetText(msg)
				hint.SetVisible(msg != "")
				if bad {
					hint.RemoveCSSClass("dimmed")
					hint.AddCSSClass("error")
					addr.AddCSSClass("error")
				} else {
					hint.RemoveCSSClass("error")
					hint.AddCSSClass("dimmed")
					addr.RemoveCSSClass("error")
				}
			})
			// Screen readers read the hint with the field.
			describe(addr, msg)
			enabled := !bad && linkAddress(addr.Text()) != ""
			if label, ok := textOf(); ok {
				enabled = enabled && strings.TrimSpace(label) != ""
			}
			dref.Do(func(d *adw.AlertDialog) { d.SetResponseEnabled("ok", enabled) })
		})
	}
	addr.ConnectChanged(func() {
		if !fromClipboard {
			typed = true
		}
		fromClipboard = false
		update()
	})
	if text != nil {
		text.ConnectChanged(update)
	}
	update()

	d.ConnectResponse(func(response string) {
		e := ws.Value()
		if e == nil {
			return
		}
		if response == "ok" {
			label, _ := textOf()
			addrRef.Do(func(addr *adw.EntryRow) { e.setLinkFromDialog(target, label, linkAddress(addr.Text())) })
		}
		if target != nil {
			e.buffer.DeleteMark(target.start)
			e.buffer.DeleteMark(target.end)
		}
		e.view.GrabFocus()
	})

	// The first field has the focus: the link text, or the address.
	first := addr
	if text != nil {
		first = text
	}
	d.SetFocus(first)
	d.Present(e.view)

	// A new link may come from the clipboard: once, only if nothing was
	// typed into the address before it arrives.
	if !edit {
		clip := e.view.Clipboard()
		clip.ReadTextAsync(context.Background(), func(res gio.AsyncResulter) {
			s, err := clip.ReadTextFinish(res)
			s = strings.TrimSpace(s)
			if err != nil || s == "" || strings.ContainsAny(s, "\n\t ") || !scheme.MatchString(s) || !richtext.SafeLink(s) {
				return
			}
			addrRef.Do(func(addr *adw.EntryRow) {
				if typed || addr.Text() != "" {
					return
				}
				fromClipboard = true
				addr.SetText(s)
				fromClipboard = true
				update()
				if text := addr.Delegate(); text != nil && text.HasFocus() {
					addr.SelectRegion(0, -1)
				}
			})
		})
	}
}

// describe sets the accessible description of an entry row's text field.
func describe(row *adw.EntryRow, msg string) {
	text := row.Delegate()
	if text == nil {
		return
	}
	base := &text.Widget
	if msg == "" {
		base.ResetProperty(gtk.AccessiblePropertyDescription)
		return
	}
	base.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyDescription}, []coreglib.Value{*coreglib.NewValue(msg)})
}

// setLinkFromDialog links target to href or, without a target, inserts
// label linked to href at the cursor: one step in the history.
func (e *Editor) setLinkFromDialog(target *linkTarget, label, href string) {
	if href == "" || !richtext.SafeLink(href) {
		return
	}
	if target != nil {
		start, end := e.buffer.IterAtMark(target.start), e.buffer.IterAtMark(target.end)
		if start.Compare(end) >= 0 {
			return
		}
		e.checkpoint()
		e.removeLinks(start, end)
		e.buffer.ApplyTag(e.linkTag(href), start, end)
		e.notify()
		return
	}
	label = strings.TrimSpace(label)
	if label == "" {
		return
	}
	e.buffer.BeginUserAction()
	e.buffer.DeleteSelection(true, true)
	from := e.buffer.IterAtMark(e.buffer.GetInsert()).Offset()
	e.buffer.InsertInteractiveAtCursor(label, true)
	to := e.buffer.IterAtMark(e.buffer.GetInsert()).Offset()
	start, end := e.buffer.IterAtOffset(from), e.buffer.IterAtOffset(to)
	e.removeLinks(start, end)
	e.buffer.ApplyTag(e.linkTag(href), start, end)
	e.buffer.EndUserAction()
	e.syncButtons()
}
