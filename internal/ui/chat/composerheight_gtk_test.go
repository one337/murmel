package chat

import (
	"strings"
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The message field is as high as its text up to a third of the window,
// also when the window changes its size: the messages stay in view.
func TestGTKMessageFieldHeight(t *testing.T) {
	needGTK(t)
	v, _, win := chatWindowWith(t)
	c := v.channel.composer
	field := func() int { return gtk.BaseWidget(c.view.Parent()).Height() }
	is := func(height, want int) func() bool {
		return func() bool { return win.Height() == height && field() == want }
	}
	var one int
	waitUntil(t, "the field", func() bool { one = field(); return one > 0 })
	onMain(func() { c.buffer.SetText(strings.Repeat("line\n", 80)) })
	waitUntil(t, "a third of 500 px", is(500, 166))
	for _, h := range []int{900, 390, 660} {
		onMain(func() { win.SetDefaultSize(600, h) })
		waitUntil(t, "a third of the window's new height", is(h, h/composerShare))
		onMain(func() {
			if list := v.channel.scroll.Height(); list < h/4 {
				t.Errorf("%d px: %d px are left for the messages", h, list)
			}
		})
	}
	onMain(func() { c.buffer.SetText("line") })
	waitUntil(t, "one line again", is(660, one))

	// Out of its window and in another one.
	onMain(func() {
		c.buffer.SetText(strings.Repeat("line\n", 80))
		win.SetChild(nil)
	})
	other := func() (w *gtk.Window) {
		onMain(func() {
			w = gtk.NewWindow()
			w.SetDefaultSize(600, 750)
			w.SetChild(v.Root())
			w.Present()
		})
		return w
	}()
	defer onMain(func() { other.Destroy() })
	waitUntil(t, "a third of another window", func() bool { return other.Height() == 750 && field() == 250 })
	if !coreglib.ObjectEq(c.view.Root(), other) {
		t.Error("the field is not in the other window")
	}
}

// A table that is pasted shows whole: the field gets the height it needs.
func TestGTKMessageFieldFitsATable(t *testing.T) {
	needGTK(t)
	onMain(func() {
		sheet := gtk.NewCSSProvider()
		sheet.LoadFromPath("../../../data/style.css")
		display := gdk.DisplayGetDefault()
		gtk.StyleContextAddProviderForDisplay(display, sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		t.Cleanup(func() { onMain(func() { gtk.StyleContextRemoveProviderForDisplay(display, sheet) }) })
	})
	v, _, _ := chatWindowWith(t)
	c := v.channel.composer
	const table = `<table><tr><td>Day</td><td>Time</td></tr><tr><td>Thursday</td><td>20:00</td></tr><tr><td>Friday</td><td></td></tr></table>`
	paste := func() {
		c.view.Clipboard().SetContent(gdk.NewContentProviderForBytes("text/html", glib.NewBytes([]byte(table))))
		c.view.Emit("paste-clipboard")
	}
	// More than once: GTK does not always ask for too little.
	for i := range 9 {
		onMain(func() {
			c.ed.Focus()
			c.buffer.SetText(strings.Repeat("line\n", i%3))
			c.buffer.PlaceCursor(c.buffer.EndIter())
		})
		settleFrames()
		onMain(paste)
		waitUntil(t, "a field without scrolling", func() bool {
			adj := c.view.VAdjustment()
			return strings.Contains(c.ed.HTML(), "Friday") && adj.Upper() >= 99 && adj.Upper() <= adj.PageSize()
		})
		onMain(func() {
			c.view.Emit("select-all", true)
			c.buffer.DeleteSelection(true, true)
		})
		waitUntil(t, "an empty field", func() bool { return c.view.VAdjustment().Upper() < 80 })
	}
}
