package chat

import (
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/clicktest"
	"github.com/one337/murmel/internal/ui/rendertest"
	"github.com/one337/murmel/internal/ui/richtext"
)

// listInFocus is the text view of a list in a message that has the focus.
func listInFocus(win *gtk.Window) *gtk.TextView {
	if v, ok := gtk.BaseWidget(win.Focus()).Cast().(*gtk.TextView); ok && v.HasCSSClass("rich-select") {
		return v
	}
	return nil
}

// One drag of the pointer selects over the items of a list in a message, as
// does the keyboard after Enter; the copied text is pasted as it is shown.
func TestGTKChatSelectsOverListItems(t *testing.T) {
	needGTK(t)
	for _, l := range []look{lookBubbles, lookClassic} {
		_, _, win, c := keyChat(t, l)
		var r *chatRow
		onMain(func() {
			st := rowStyle{kind: rowMessage, sender: "anna", blocks: richtext.Parse(`<ol><li>aaaaaa</li><li><b>bb</b><ul><li>cc</li></ul></li><li>dddddd</li></ol>`)}
			c.append(st)
			r = c.hist.items[len(c.hist.items)-1]
			if len(r.texts) != 4 || len(r.selectable) != 1 {
				t.Errorf("look %d: %d texts and %d that can be selected, want 4 and 1", l, len(r.texts), len(r.selectable))
			}
		})
		var x, from, to int
		waitUntil(t, "the message", func() bool {
			_, y, ok := clicktest.Center(r.texts[0])
			x2, y2, ok2 := clicktest.Center(r.texts[3])
			same := ok && ok2 && x2 == x && y == from && y2 == to && y2 > y
			x, from, to = x2, y, y2
			return same
		})
		if err := clicktest.Drag(x, from, to); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, "a selection", func() bool { v := listInFocus(win); return v != nil && v.Buffer().HasSelection() })
		onMain(func() {
			b := listInFocus(win).Buffer()
			if start, end, _ := b.SelectionBounds(); !strings.Contains(b.Text(start, end, false), "a\n2. bb\n◦ cc\n3. d") {
				t.Errorf("look %d: selected %q", l, b.Text(start, end, false))
			}
			c.onKey(gdk.KEY_Escape, 0) // back to the message
			if b.HasSelection() {
				t.Errorf("look %d: still selected after Escape", l)
			}
		})
		// The X server says so some time later, and that must not come after
		// the next selection.
		waitUntil(t, "the end of the selection", func() bool { return !win.PrimaryClipboard().IsLocal() })
		onMain(func() {
			c.onKey(gdk.KEY_Return, 0)
			v := listInFocus(win)
			if v == nil {
				t.Errorf("look %d: Enter does not go into the text", l)
				return
			}
			v.Emit("select-all", true)
			v.Emit("copy-clipboard")
			c.composer.ed.Load(nil)
			c.composer.view.Emit("paste-clipboard")
		})
		const want = "1. aaaaaa\n2. bb\n◦ cc\n3. dddddd"
		waitUntil(t, "the pasted text", func() bool { return c.composer.buffer.CharCount() == len([]rune(want)) })
		onMain(func() {
			if got := fieldTextNow(c.composer); got != want {
				t.Errorf("look %d: pasted %q, want %q", l, got, want)
			}
		})
		// The middle button of the mouse pastes what is selected.
		onMain(func() {
			c.composer.ed.Load(nil)
			c.composer.buffer.PasteClipboard(win.PrimaryClipboard(), nil, true)
		})
		waitUntil(t, "the text pasted again", func() bool { return c.composer.buffer.CharCount() >= len([]rune(want)) })
		onMain(func() {
			if got, plain := c.composer.ed.HTML(), "<p>1. aaaaaa</p><p>2. bb</p><p>◦ cc</p><p>3. dddddd</p>"; got != plain {
				t.Errorf("look %d: pasted %q, want %q", l, got, plain)
			}
			it := c.composer.buffer.StartIter()
			if n := len(it.Tags()); n != 0 {
				t.Errorf("look %d: pasted with %d marks", l, n)
			}
		})
	}
}

// fieldTextNow is the text in the message field. Main loop only.
func fieldTextNow(c *composer) string {
	return c.buffer.Text(c.buffer.StartIter(), c.buffer.EndIter(), false)
}

// The text for selecting is not seen, only what is selected of it.
func TestGTKChatListTextIsNotDrawnTwice(t *testing.T) {
	needGTK(t)
	onMain(func() {
		sheet := gtk.NewCSSProvider()
		sheet.LoadFromPath("../../../data/style.css")
		display := gdk.DisplayGetDefault()
		gtk.StyleContextAddProviderForDisplay(display, sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		t.Cleanup(func() { onMain(func() { gtk.StyleContextRemoveProviderForDisplay(display, sheet) }) })
	})
	_, _, win, c := keyChat(t, lookBubbles)
	var r *chatRow
	onMain(func() {
		c.append(rowStyle{kind: rowMessage, sender: "anna", blocks: richtext.Parse(`<ul><li>one <u>two</u></li><li><font color="red">three</font> <a href="https://example.org/">four</a></li></ul>`)})
		r = c.hist.items[len(c.hist.items)-1]
	})
	var view *gtk.TextView
	waitUntil(t, "the list", func() bool {
		w := findWidget(r.row, func(w gtk.Widgetter) bool { return gtk.BaseWidget(w).HasCSSClass("rich-select") })
		if w == nil || gtk.BaseWidget(w).Width() == 0 {
			return false
		}
		view = gtk.BaseWidget(w).Cast().(*gtk.TextView)
		return win.IsActive()
	})
	drawn := func() (n int) {
		p, _ := rendertest.Draw(view)
		for i := 3; i < len(p.RGBA); i += 4 {
			if p.RGBA[i] != 0 {
				n++
			}
		}
		return n
	}
	onMain(func() {
		c.setTextRow(r)
		if n := drawn(); n != 0 {
			t.Errorf("%d pixels of the text are drawn a second time", n)
		}
		view.GrabFocus()
		view.Emit("select-all", true)
	})
	waitUntil(t, "the selection", func() bool { return drawn() > 200 })
	onMain(func() { view.Buffer().PlaceCursor(view.Buffer().StartIter()) })
	waitUntil(t, "the text cursor alone", func() bool { n := drawn(); return n > 5 && n < 100 })
}
