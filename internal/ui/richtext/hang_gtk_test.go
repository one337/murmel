package richtext

import (
	"runtime"
	"strings"
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/ui/gsignaltest"
)

// The further lines of a list item stand below the text of the first, in
// every font size; text with tabs of its own keeps GTK's tab stops.
func TestGTKItemLinesHang(t *testing.T) {
	needGTK(t)
	x := func(l *gtk.Label, word string) int {
		text := l.Layout().Text()
		return l.Layout().IndexToPos(strings.Index(text, word)).X() / pango.SCALE
	}
	for _, class := range []string{"body", "title-1"} {
		var win *gtk.Window
		var item, code *gtk.Label
		onMain(func() {
			box, texts := BuildText(Parse("<ul><li>one<br/>two<br/><br/><b>three</b></li></ul>"), Options{})
			item = texts[0]
			codeBox, texts := BuildText(Parse("<pre>a\n\tb</pre>"), Options{})
			code = texts[0]
			box.Append(codeBox)
			for _, l := range []*gtk.Label{item, code} {
				l.AddCSSClass(class)
			}
			win = gtk.NewWindow()
			win.SetChild(box)
			win.Present()
		})
		t.Cleanup(func() { onMain(func() { win.Destroy() }) })
		waitFor(t, "the text", func() bool { return item.IsDrawable() && item.Tabs() != nil })
		onMain(func() {
			one, two, three := x(item, "one"), x(item, "two"), x(item, "three")
			if one <= 0 || two != one || three != one {
				t.Errorf("%s: the item's lines start at %d, %d and %d px, want the same", class, one, two, three)
			}
			if code.Tabs() != nil {
				t.Errorf("%s: text with tabs of its own has other tab stops", class)
			}
		})
	}
}

// They still do after the desktop's font or text size changes, whether the
// text is shown meanwhile or not.
func TestGTKItemLinesHangAfterAFontChange(t *testing.T) {
	needGTK(t)
	var win *gtk.Window
	var item *gtk.Label
	onMain(func() {
		box, texts := BuildText(Parse("<ul><li>one<br/>two</li></ul>"), Options{})
		item = texts[0]
		win = gtk.NewWindow()
		win.SetDefaultSize(600, 400)
		win.SetChild(box)
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	x := func(word string) int {
		return item.Layout().IndexToPos(strings.Index(item.Layout().Text(), word)).X() / pango.SCALE
	}
	last := 0
	waitFor(t, "the text", func() bool {
		last = x("one")
		return item.Width() > 400 && last > 0 && x("two") == last
	})
	for _, c := range []struct {
		name, property string
		value          any
		hidden         bool
	}{
		{"font", "gtk-font-name", "Sans 20", false},
		{"text size", "gtk-xft-dpi", 192 * 1024, false},
		{"font while hidden", "gtk-font-name", "Sans 40", true},
	} {
		onMain(func() {
			set := gtk.SettingsGetDefault()
			before := set.ObjectProperty(c.property)
			t.Cleanup(func() { onMain(func() { set.SetObjectProperty(c.property, before) }) })
			if c.hidden {
				item.SetVisible(false)
			}
			set.SetObjectProperty(c.property, c.value)
			item.SetVisible(true)
		})
		waitFor(t, "the lines to line up after a change of the "+c.name, func() bool {
			one := x("one")
			return item.IsDrawable() && one > last && x("two") == one
		})
		onMain(func() { last = x("one") })
	}
}

// Text with a list item is freed when it goes away, and nothing watches
// the font for it any more.
func TestGTKHangingTextIsFreed(t *testing.T) {
	needGTK(t)
	// Signal handlers are numbered in order: those connected to the
	// settings since from and still there.
	settings := func() *coreglib.Object { return coreglib.BaseObject(gtk.SettingsGetDefault()) }
	number := func() coreglib.SignalHandle {
		h := settings().NotifyProperty("gtk-font-name", func() {})
		settings().HandlerDisconnect(h)
		return h
	}
	watching := func(from coreglib.SignalHandle) (n int) {
		for h, end := from, number(); h < end; h++ {
			if gsignaltest.Connected(settings(), h) {
				n++
			}
		}
		return n
	}
	freed := false
	var win *gtk.Window
	var from coreglib.SignalHandle
	onMain(func() {
		win = gtk.NewWindow()
		win.SetChild(gtk.NewLabel("x"))
		win.Present()
	})
	// The window has handlers of its own there.
	waitFor(t, "the window", func() bool { return gtk.BaseWidget(win.Child()).IsDrawable() })
	onMain(func() {
		from = number()
		win.SetChild(Build(Parse("<ul><li>one<br/>two</li></ul>"), Options{}))
		coreglib.WeakRefObject(gtk.BaseWidget(win.Child()).FirstChild(), func() { freed = true })
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	waitFor(t, "the text", func() bool { return gtk.BaseWidget(win.Child()).IsDrawable() })
	onMain(func() {
		if n := watching(from); n != 2 {
			t.Errorf("%d handlers watch the font and the text size while the text is shown, want 2", n)
		}
		win.SetChild(nil)
		if n := watching(from); n != 0 {
			t.Errorf("%d handlers left after the text went away", n)
		}
	})
	waitFor(t, "the text to be freed", func() bool {
		runtime.GC()
		return freed
	})
}
