package richtext

import (
	"runtime"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/gsignaltest"
)

// Text in a colour is freed when it goes away, and nothing watches the
// style for it any more.
func TestGTKColoredTextIsFreed(t *testing.T) {
	needGTK(t)
	// Signal handlers are numbered in order: those connected to the style
	// manager since from and still there.
	style := func() *coreglib.Object { return coreglib.BaseObject(adw.StyleManagerGetDefault()) }
	number := func() coreglib.SignalHandle {
		h := style().NotifyProperty("dark", func() {})
		style().HandlerDisconnect(h)
		return h
	}
	watching := func(from coreglib.SignalHandle) (n int) {
		for h, end := from, number(); h < end; h++ {
			if gsignaltest.Connected(style(), h) {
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
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	waitFor(t, "the window", func() bool { return gtk.BaseWidget(win.Child()).IsDrawable() })
	onMain(func() {
		from = number()
		win.SetChild(Build(Parse(`<font color="yellow">a</font><hr/>no color`), Options{}))
		coreglib.WeakRefObject(gtk.BaseWidget(win.Child()).FirstChild(), func() { freed = true })
	})
	waitFor(t, "the text", func() bool { return gtk.BaseWidget(win.Child()).IsDrawable() })
	onMain(func() {
		if n := watching(from); n != 3 {
			t.Errorf("%d handlers watch the style while the text is shown, want 3 for the one in a colour", n)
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

// Text without a colour of its own is left alone, and links in coloured text
// still lead where they did.
func TestGTKColoredTextKeepsItsLinks(t *testing.T) {
	needGTK(t)
	var win *gtk.Window
	var labels []*gtk.Label
	sheet, display := gtk.NewCSSProvider(), gdk.DisplayGetDefault()
	onMain(func() {
		sheet.LoadFromString(".rich-base { color: white; } .rich-tint { color: transparent; }")
		gtk.StyleContextAddProviderForDisplay(display, sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		var box *gtk.Box
		box, labels, _ = BuildText(Parse(`<font color="yellow">a <a href="https://example.org/">b</a></font><hr/>c`), Options{})
		win = gtk.NewWindow()
		win.SetChild(box)
		win.Present()
	})
	t.Cleanup(func() {
		onMain(func() {
			win.Destroy()
			gtk.StyleContextRemoveProviderForDisplay(display, sheet)
		})
	})
	waitFor(t, "the text", func() bool { return labels[0].IsDrawable() })
	onMain(func() {
		if m := labels[0].Label(); !strings.Contains(m, `<a href="https://example.org/">b</a>`) || strings.Contains(m, "#ffff00") {
			t.Errorf("the text became %q", m)
		}
		if got := labels[0].Text(); got != "a b" {
			t.Errorf("text %q", got)
		}
		if m := labels[1].Label(); m != "c" {
			t.Errorf("the text without a colour became %q", m)
		}
	})
}
