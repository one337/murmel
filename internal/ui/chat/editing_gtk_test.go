package chat

import (
	"slices"
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/gsignaltest"
)

// press presses a key in the message field: the key controllers before
// the view take it first, as with the keyboard. Main loop only.
func press(c *composer, keyval uint, state gdk.ModifierType) bool {
	ctrls := c.view.ObserveControllers()
	for _, phase := range []gtk.PropagationPhase{gtk.PhaseCapture, gtk.PhaseTarget, gtk.PhaseBubble} {
		for i := uint(0); i < ctrls.NItems(); i++ {
			k, ok := ctrls.Item(i).Cast().(*gtk.EventControllerKey)
			if ok && k.PropagationPhase() == phase && gsignaltest.EmitKeyPressed(k, keyval, 0, uint(state)) {
				return true
			}
		}
	}
	return false
}

const ctrl, ctrlShift = gdk.ControlMask, gdk.ControlMask | gdk.ShiftMask

// typed enters text as typing does; "\n" is Shift+Enter.
func typed(c *composer, text string) {
	for _, r := range text {
		c.view.Emit("insert-at-cursor", string(r))
	}
}

// editingField is the open message field of a channel and what it sends.
func editingField(t *testing.T) (*composer, *bus.Bus, *sentRecorder) {
	t.Helper()
	v, b, rec, _ := lockWindow(t, 600, perms(textAllowed), perms(textAllowed))
	c := v.channel.composer
	waitUntil(t, "the field to be editable", func() bool { return c.view.Editable() })
	return c, b, rec
}

// menuEntry reports whether the entry with this label shows in the
// field's context menu, or in a submenu, and can be chosen. It opens the
// menu with the Menu key and closes it again.
func menuEntry(c *composer, label string) bool {
	press(c, gdk.KEY_Menu, 0)
	on := false
	for _, w := range descendants(c.frame) {
		m, ok := w.(*gtk.PopoverMenu)
		if !ok || !m.IsVisible() {
			continue
		}
		for _, d := range descendants(m) {
			if typeName(d) == "GtkModelButton" && coreglib.BaseObject(d).ObjectProperty("text") == label {
				on = gtk.BaseWidget(d).Visible() && gtk.BaseWidget(d).IsSensitive()
			}
		}
		m.Popdown()
	}
	return on
}

// Heading, list, bold and links in a message: made with the shortcuts,
// sent on Enter; Shift+Enter twice ends the list.
func TestGTKMessageWithHeadingAndList(t *testing.T) {
	needGTK(t)
	c, _, rec := editingField(t)
	onMain(func() {
		typed(c, "Tonight")
		press(c, gdk.KEY_H, ctrlShift)
		typed(c, "\n")
		press(c, gdk.KEY_L, ctrlShift)
		typed(c, "bring snacks\nsee https://example.org/a\n\nbye ")
		press(c, gdk.KEY_b, ctrl)
		typed(c, "all")
		if !press(c, gdk.KEY_Return, 0) {
			t.Error("Enter was not taken")
		}
	})
	want := `<h2>Tonight</h2><ul><li>bring snacks</li><li>see <a href="https://example.org/a">https://example.org/a</a></li></ul>bye <b>all</b>`
	if got := rec.sent; len(got) != 1 || got[0] != want {
		t.Errorf("sent %q\nwant %q", got, want)
	}
	if got := fieldText(c); got != "" {
		t.Errorf("the field holds %q after sending", got)
	}
}

// Undo takes back formatting as well as text, one step each; a message
// that was sent does not come back.
func TestGTKMessageUndo(t *testing.T) {
	needGTK(t)
	c, _, rec := editingField(t)
	html := func() string { h, _ := c.message(); return h }
	onMain(func() {
		typed(c, "hello")
		c.buffer.SelectRange(c.buffer.StartIter(), c.buffer.EndIter())
		press(c, gdk.KEY_b, ctrl)
		if got := html(); got != "<b>hello</b>" {
			t.Errorf("bold: %q", got)
		}
		press(c, gdk.KEY_z, ctrl)
		if got := html(); got != "hello" {
			t.Errorf("after undo: %q", got)
		}
		press(c, gdk.KEY_Z, ctrlShift)
		if got := html(); got != "<b>hello</b>" {
			t.Errorf("after redo: %q", got)
		}
		press(c, gdk.KEY_Return, 0)
		press(c, gdk.KEY_z, ctrl)
		if got := html(); got != "" {
			t.Errorf("undo after sending brought back %q", got)
		}
	})
	if rec.count() != 1 {
		t.Errorf("%d messages sent, want 1", rec.count())
	}
}

// The counter and the limit take the formatting along as it is made.
func TestGTKMessageLengthCountsFormatting(t *testing.T) {
	needGTK(t)
	c, _, rec := editingField(t)
	onMain(func() {
		c.SetMaxMessageLength(10)
		typed(c, "123456789")
		if c.counter.Text() != "9 / 10" || !c.sendBtn.Sensitive() {
			t.Errorf("counter %q, send %v", c.counter.Text(), c.sendBtn.Sensitive())
		}
		c.buffer.SelectRange(c.buffer.StartIter(), c.buffer.EndIter())
		press(c, gdk.KEY_b, ctrl)
		if c.counter.Text() != "16 / 10" || c.sendBtn.Sensitive() {
			t.Errorf("bold: counter %q, send %v", c.counter.Text(), c.sendBtn.Sensitive())
		}
		press(c, gdk.KEY_Return, 0)
	})
	if rec.count() != 0 || fieldText(c) != "123456789" {
		t.Errorf("%d messages sent, the field holds %q", rec.count(), fieldText(c))
	}
}

// Where the server takes no formatting, the shortcuts and the menu make
// none; text goes as before. The same in a locked field.
func TestGTKMessageWithoutFormatting(t *testing.T) {
	needGTK(t)
	c, b, rec := editingField(t)
	formatting := []string{"Link…", "Table", "Attach Image…", "Bold", "Heading", "Bullet List"}
	onMain(func() {
		for _, name := range formatting {
			if !menuEntry(c, name) {
				t.Errorf("%s not offered on a server with formatting", name)
			}
		}
	})
	off := false
	b.Emit(bus.ServerConfigUpdated{AllowHTML: &off})
	waitUntil(t, "the server's setting", func() bool { return !c.htmlAllowed })
	tryAll := func() {
		for _, k := range []struct {
			key  uint
			mods gdk.ModifierType
		}{{gdk.KEY_b, ctrl}, {gdk.KEY_i, ctrl}, {gdk.KEY_H, ctrlShift}, {gdk.KEY_L, ctrlShift}, {gdk.KEY_k, ctrl}} {
			c.buffer.SelectRange(c.buffer.StartIter(), c.buffer.EndIter())
			press(c, k.key, k.mods)
			if got, _ := c.message(); got != "plain" {
				t.Errorf("key %d made %q", k.key, got)
			}
		}
		for _, name := range formatting {
			if menuEntry(c, name) {
				t.Errorf("%s offered", name)
			}
		}
		if c.root.Root().Cast().(*gtk.Window).Focus() == nil {
			t.Error("the focus left the field")
		}
	}
	onMain(func() {
		c.view.GrabFocus()
		typed(c, "plain")
		tryAll()
		c.buffer.PlaceCursor(c.buffer.EndIter())
	})
	on := true
	b.Emit(bus.ServerConfigUpdated{AllowHTML: &on})
	waitUntil(t, "the server's setting", func() bool { return c.htmlAllowed })
	onMain(func() {
		c.SetLocked("no")
		tryAll()
		c.SetLocked("")
		press(c, gdk.KEY_Return, 0)
	})
	if !slices.Equal(rec.sent, []string{"plain"}) {
		t.Errorf("sent %q", rec.sent)
	}
}

// Paste in the context menu is available for an image too, where the
// field attaches it, and attaches it.
func TestGTKMessageMenuPastesAnImage(t *testing.T) {
	needGTK(t)
	c, _, _ := editingField(t)
	onMain(func() {
		c.view.Clipboard().SetContent(gdk.NewContentProviderForBytes("image/png", glib.NewBytes(pngData(t, 12, 8))))
		if !menuEntry(c, "Paste") || menuEntry(c, "Paste Without Formatting") {
			t.Error("with an image in the clipboard: Paste not offered, or Paste Without Formatting")
		}
		c.view.ActivateAction("richedit.paste", nil)
	})
	waitAttached(t, c)
}

// The context menu attaches an image where the server takes images.
func TestGTKMessageMenuAttachesAnImage(t *testing.T) {
	needGTK(t)
	c, _, _ := editingField(t)
	onMain(func() {
		for _, limit := range []int{0, defaultImageMessageLength} {
			c.SetImageLimit(limit)
			if got := menuEntry(c, "Attach Image…"); got != (limit > 0) {
				t.Errorf("limit for images %d: offered %v", limit, got)
			}
		}
	})
}

// The field has no tooltip: its keys are in the shortcuts window and in
// its description for screen readers.
func TestGTKMessageFieldHasNoTooltip(t *testing.T) {
	needGTK(t)
	c, _, _ := editingField(t)
	onMain(func() {
		if got := c.view.TooltipText(); got != "" {
			t.Errorf("tooltip %q", got)
		}
	})
}
