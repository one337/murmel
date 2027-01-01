package chat

import (
	"context"
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
)

// shownButtons are the buttons the field shows.
func shownButtons(c *composer) []FieldButton {
	var out []FieldButton
	for _, b := range FieldButtons {
		if c.buttons[b].Visible() {
			out = append(out, b)
		}
	}
	return out
}

// allButtons is the setting with every button shown, or none.
func allButtons(on bool) map[string]bool {
	out := map[string]bool{}
	for _, b := range FieldButtons {
		out[string(b)] = on
	}
	return out
}

// The message field has the default buttons until the user chooses others:
// that shows at once in every conversation, also in one opened later.
func TestGTKFieldShowsTheChosenButtons(t *testing.T) {
	needGTK(t)
	v, b, _, _ := lockWindow(t, 600, perms(textAllowed), perms(textAllowed))
	b.Emit(bus.UserAdded{User: bus.UserInfo{Session: 9, Name: "bert", Channel: 4}})
	waitUntil(t, "the second user", func() bool { _, ok := v.bus.State().Users[9]; return ok })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st := settings.NewMemory()
	check := func(what string, want ...FieldButton) {
		t.Helper()
		for _, c := range v.all() {
			if got := shownButtons(c.composer); !slices.Equal(got, want) {
				t.Errorf("%s, %s: %v, want %v", what, c.page.Tag(), got, want)
			}
		}
	}
	onMain(func() {
		check("without settings", ButtonBold, ButtonItalic, ButtonEmoji, ButtonImage)
		st.SetChatButtons(map[string]bool{"underline": true, "image": false})
		v.UseSettings(ctx, st)
		check("stored before", ButtonBold, ButtonItalic, ButtonUnderline, ButtonEmoji)
		st.SetChatButtons(nil)
		v.OpenConversation(7)
		if len(v.all()) != 2 {
			t.Errorf("%d conversations, want the channel and a private one", len(v.all()))
		}
		check("default", ButtonBold, ButtonItalic, ButtonEmoji, ButtonImage)
		st.SetChatButtons(map[string]bool{"bold": false, "lists": true, "table": true})
		check("chosen", ButtonItalic, ButtonLists, ButtonEmoji, ButtonImage, ButtonTable)
		v.OpenConversation(9)
		if len(v.all()) != 3 {
			t.Errorf("%d conversations, want a third", len(v.all()))
		}
		check("opened later", ButtonItalic, ButtonLists, ButtonEmoji, ButtonImage, ButtonTable)
	})
}

// A server without formatting or images hides their buttons, chosen or
// not, and the choice is back where it takes them.
func TestGTKFieldButtonsTheServerTakes(t *testing.T) {
	needGTK(t)
	onMain(func() {
		c := newComposer()
		c.SetButtons(allButtons(true))
		check := func(what string, want ...FieldButton) {
			t.Helper()
			if got := shownButtons(c); !slices.Equal(got, want) {
				t.Errorf("%s: %v, want %v", what, got, want)
			}
		}
		check("all chosen", FieldButtons...)
		c.SetImageLimit(0)
		check("no images", ButtonBold, ButtonItalic, ButtonUnderline, ButtonLists, ButtonEmoji, ButtonTable)
		c.SetHTMLAllowed(false)
		check("no formatting", ButtonEmoji)
		c.SetImageLimit(defaultImageMessageLength)
		check("no formatting, but a limit for images", ButtonEmoji)
		c.SetButtons(map[string]bool{"emoji": false})
		check("no formatting, no emoji chosen")
		c.SetHTMLAllowed(true)
		check("formatting again", ButtonBold, ButtonItalic, ButtonImage)
	})
}

// Hiding every button takes nothing away but the buttons: shortcuts and
// the context menu format and insert as before, and the row with the send
// button keeps its height.
func TestGTKHiddenButtonsTurnNothingOff(t *testing.T) {
	needGTK(t)
	c, _, rec := editingField(t)
	var before, after int
	onMain(func() { before = c.toolbar.Height() })
	onMain(func() {
		c.SetButtons(allButtons(false))
		if got := shownButtons(c); len(got) != 0 {
			t.Errorf("still shown: %v", got)
		}
		for _, k := range []struct {
			key  uint
			text string
		}{{gdk.KEY_b, "b"}, {gdk.KEY_i, "i"}, {gdk.KEY_u, "u"}} {
			press(c, k.key, ctrl)
			typed(c, k.text)
			press(c, k.key, ctrl)
		}
		for _, entry := range []string{"Bold", "Italic", "Underline", "Bullet List", "Emoji", "Table", "Attach Image…"} {
			if !menuEntry(c, entry) {
				t.Errorf("%s is not in the menu", entry)
			}
		}
	})
	waitUntil(t, "the row to be laid out", func() bool { after = c.toolbar.Height(); return !c.buttons[ButtonBold].Mapped() && after > 0 })
	if after != before {
		t.Errorf("the row is %d px high without buttons, %d with them", after, before)
	}
	onMain(func() {
		press(c, gdk.KEY_L, ctrlShift)
		press(c, gdk.KEY_Return, 0)
	})
	want := "<ul><li><b>b</b><i>i</i><u>u</u></li></ul>"
	if got := rec.sent; len(got) != 1 || got[0] != want {
		t.Errorf("sent %q, want %q", got, want)
	}
}
