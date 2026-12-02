package chat

import (
	"testing"
	"unicode/utf8"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/i18n"
)

func typeName(w gtk.Widgetter) string {
	return coreglib.BaseObject(w).TypeFromInstance().Name()
}

// descendants lists w and everything below it, popovers included.
func descendants(w gtk.Widgetter) []gtk.Widgetter {
	out := []gtk.Widgetter{w}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		out = append(out, descendants(c)...)
	}
	return out
}

// shownChooser is the emoji chooser on screen in win, or nil.
func shownChooser(win *gtk.Window) gtk.Widgetter {
	for _, w := range descendants(win) {
		if typeName(w) == "GtkEmojiChooser" && gtk.BaseWidget(w).Mapped() {
			return w
		}
	}
	return nil
}

// emojiButton is the composer's emoji button, found by its tooltip.
func emojiButton(c *composer) *gtk.Widget {
	for _, w := range descendants(c.toolbar) {
		if b := gtk.BaseWidget(w); b.TooltipText() == i18n.Tr("Insert emoji (Ctrl+.)") {
			return b
		}
	}
	return nil
}

// emojiField is a connected channel conversation whose message field
// holds "ab" with the cursor between a and b and the focus in the field.
func emojiField(t *testing.T) (*composer, *gtk.Window, *sentRecorder) {
	t.Helper()
	v, _, rec, win := lockWindow(t, 600, perms(textAllowed), perms(textAllowed))
	c := v.channel.composer
	waitUntil(t, "the field to be editable", func() bool { return c.view.Editable() })
	onMain(func() {
		c.buffer.SetText("ab")
		c.buffer.PlaceCursor(c.buffer.IterAtOffset(1))
		c.view.GrabFocus()
	})
	return c, win, rec
}

// openChooser clicks the emoji button and waits for the chooser.
func openChooser(t *testing.T, c *composer, win *gtk.Window) gtk.Widgetter {
	t.Helper()
	found := false
	onMain(func() {
		if b := emojiButton(c); b != nil {
			found = true
			b.Activate()
		}
	})
	if !found {
		t.Fatal("no emoji button in the composer")
	}
	var chooser gtk.Widgetter
	waitUntil(t, "the emoji chooser", func() bool { chooser = shownChooser(win); return chooser != nil })
	return chooser
}

// emojiText is the text of an emoji item of the chooser.
func emojiText(item gtk.Widgetter) string {
	for _, w := range descendants(item) {
		if typeName(w) == "GtkLabel" {
			text, _ := coreglib.BaseObject(w).ObjectProperty("label").(string)
			return text
		}
	}
	return ""
}

// pickFirst chooses the first emoji the chooser shows, the way a click or
// Enter on it does (the item's activate), and returns its text.
func pickFirst(t *testing.T, chooser gtk.Widgetter) string {
	t.Helper()
	var child *gtk.Widget
	var text string
	waitUntil(t, "emojis in the chooser", func() bool {
		for _, w := range descendants(chooser) {
			if typeName(w) == "GtkEmojiChooserChild" && gtk.BaseWidget(w).Mapped() {
				if text = emojiText(w); text != "" {
					child = gtk.BaseWidget(w)
					return true
				}
			}
		}
		return false
	})
	onMain(func() { child.Activate() })
	return text
}

// fieldState is the field's text, the cursor offset and whether the
// field has the focus.
func fieldState(c *composer) (text string, cursor int, focus bool) {
	onMain(func() {
		text = c.buffer.Text(c.buffer.StartIter(), c.buffer.EndIter(), false)
		cursor = c.buffer.IterAtMark(c.buffer.GetInsert()).Offset()
		focus = c.view.HasFocus()
	})
	return
}

func TestGTKChosenEmojiLeavesFocusInTheField(t *testing.T) {
	needGTK(t)
	c, win, _ := emojiField(t)
	emoji := pickFirst(t, openChooser(t, c, win))
	waitUntil(t, "the chooser to close", func() bool { return shownChooser(win) == nil })
	settleFrames()
	text, cursor, focus := fieldState(c)
	if want := "a" + emoji + "b"; text != want {
		t.Errorf("text %q, want %q", text, want)
	}
	if want := 1 + utf8.RuneCountInString(emoji); cursor != want {
		t.Errorf("cursor at %d, want %d (right behind the emoji)", cursor, want)
	}
	if !focus {
		t.Errorf("focus on %s, want the message field", typeName(win.Focus()))
	}
}

// Escape in the chooser runs gtk_popover_popdown (gtk_popover_key_pressed).
func TestGTKEmojiChooserClosedLeavesFocusInTheField(t *testing.T) {
	needGTK(t)
	c, win, _ := emojiField(t)
	chooser := openChooser(t, c, win)
	onMain(func() { chooser.(interface{ Popdown() }).Popdown() })
	waitUntil(t, "the chooser to close", func() bool { return shownChooser(win) == nil })
	settleFrames()
	text, cursor, focus := fieldState(c)
	if text != "ab" || cursor != 1 {
		t.Errorf("text %q with cursor at %d, want %q at 1", text, cursor, "ab")
	}
	if !focus {
		t.Errorf("focus on %s, want the message field", typeName(win.Focus()))
	}
}

// Enter goes to the focused widget: the field sends, a button is activated.
func TestGTKEnterSendsAfterChoosingAnEmoji(t *testing.T) {
	needGTK(t)
	c, win, rec := emojiField(t)
	pickFirst(t, openChooser(t, c, win))
	waitUntil(t, "the chooser to close", func() bool { return shownChooser(win) == nil })
	settleFrames()
	onMain(func() {
		focus := win.Focus()
		if focus != nil && coreglib.BaseObject(focus).Native() == coreglib.BaseObject(c.view).Native() {
			c.onKey(gdk.KEY_Return, 0)
		} else if focus != nil {
			gtk.BaseWidget(focus).Activate()
		}
	})
	waitUntil(t, "the message to be sent", func() bool { return rec.count() == 1 })
}
