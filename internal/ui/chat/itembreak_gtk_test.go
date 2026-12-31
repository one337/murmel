package chat

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"

	"github.com/one337/murmel/internal/ui/richedit"
)

// A line break in a list item goes out as <br/> in the item and into the
// plain text as a new line; none is left at the message's ends.
func TestMessageWithAnItemBreak(t *testing.T) {
	item := func(text string) richedit.Line {
		return richedit.Line{Kind: richedit.ItemLine, Runs: []richedit.Run{{Text: text}}}
	}
	lines := trimMessage([]richedit.Line{item("eins" + richedit.ItemBreak + "zwei"), item("drei " + richedit.ItemBreak + " ")})
	if got, want := messageHTML(lines), "<ul><li>eins<br/>zwei</li><li>drei</li></ul>"; got != want {
		t.Errorf("html %s, want %s", got, want)
	}
	if got, want := richedit.PlainText(lines), "• eins\nzwei\n• drei"; got != want {
		t.Errorf("text %q, want %q", got, want)
	}
}

// Alt+Enter in the message field does not send: it breaks the line, in a
// list within the item.
func TestGTKAltEnterDoesNotSend(t *testing.T) {
	needGTK(t)
	v, _, rec, _ := lockWindow(t, 700, perms(textAllowed), nil)
	c := v.channel.composer
	onMain(func() {
		c.ed.Load(richedit.Parse("<ul><li>eins</li></ul>"))
		c.ed.Buffer().PlaceCursor(c.ed.Buffer().EndIter())
		if c.onKey(gdk.KEY_Return, gdk.AltMask) || c.onKey(gdk.KEY_KP_Enter, gdk.AltMask) {
			t.Error("the message field took Alt+Enter for itself")
		}
		if n := rec.count(); n != 0 {
			t.Errorf("%d messages sent", n)
		}
		if !c.onKey(gdk.KEY_Return, 0) {
			t.Error("Enter does not send")
		}
	})
	waitUntil(t, "Enter to send", func() bool { return rec.count() == 1 })
}
