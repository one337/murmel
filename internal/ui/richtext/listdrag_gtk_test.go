package richtext

import (
	"strings"
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/clicktest"
	"github.com/one337/murmel/internal/ui/rendertest"
)

// Selected text of a list can be dragged: at the pointer it is seen in the
// colour of the text, and what is dropped is plain text.
func TestGTKListTextIsDragged(t *testing.T) {
	needGTK(t)
	onMain(func() {
		sheet, color := gtk.NewCSSProvider(), gtk.NewCSSProvider()
		sheet.LoadFromPath("../../../data/style.css")
		color.LoadFromString(`window { color: rgb(10,120,30); font-weight: 900; }`)
		display := gdk.DisplayGetDefault()
		for _, css := range []*gtk.CSSProvider{sheet, color} {
			gtk.StyleContextAddProviderForDisplay(display, css, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
			t.Cleanup(func() { onMain(func() { gtk.StyleContextRemoveProviderForDisplay(display, css) }) })
		}
	})
	for _, c := range []struct {
		name, html, want string
		maxHeight        int
	}{
		{"short", `<ul><li><b>one</b></li><li>two</li></ul>`, "• one\n• two", 60},
		{"long", `<ul>` + strings.Repeat(`<li>`+strings.Repeat("some words ", 20)+`</li>`, 4) + `</ul>`, "", 250},
	} {
		win, list := shownList(t, c.html, 400, Options{Selectable: true})
		var got string
		var w, h int
		var seen [4]byte
		onMain(func() {
			box := win.Child().(*gtk.Box)
			target := gtk.NewLabel("here")
			target.SetSizeRequest(-1, 80)
			box.Append(target)
			drop := gtk.NewDropTarget(coreglib.TypeString, gdk.ActionCopy)
			drop.ConnectMotion(func(_, _ float64) gdk.DragAction {
				if d := gdk.BaseDrop(drop.CurrentDrop()).Drag(); d != nil {
					if p, ok := rendertest.DrawDragged(d); ok {
						w, h = p.W, p.H
						_, seen, _ = p.Contrast(0, 0, w, h)
					}
				}
				return gdk.ActionCopy
			})
			drop.ConnectDrop(func(v *coreglib.Value, _, _ float64) bool { got = v.String(); return true })
			target.AddController(drop)
			b := list.view.Buffer()
			b.SelectRange(b.StartIter(), b.EndIter())
			if c.want == "" {
				c.want = b.Text(b.StartIter(), b.EndIter(), false)
			}
		})
		var x, y, to int
		waitFor(t, "the places", func() (ok bool) {
			box := win.Child().(*gtk.Box)
			if _, to, ok = clicktest.Center(box.LastChild()); !ok || to < list.view.Height() {
				return false
			}
			x, y, ok = clicktest.Center(list.items[0].label)
			return ok
		})
		// On the first letters: the label is as wide as the list.
		var left int
		onMain(func() { left = list.items[0].label.Width()/2 - 8 })
		if err := clicktest.Drag(x-left, y, to); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the drop", func() bool { return got != "" })
		onMain(func() {
			if got != c.want {
				t.Errorf("%s: dropped %q, want %q", c.name, got, c.want)
			}
			if w == 0 || w > 250 || h == 0 || h > c.maxHeight {
				t.Errorf("%s: the picture is %d×%d", c.name, w, h)
			}
			if seen != [4]byte{10, 120, 30, 255} {
				t.Errorf("%s: the text is %v at the pointer", c.name, seen)
			}
			if list.view.HasCSSClass("dragged") {
				t.Errorf("%s: the text is still drawn twice", c.name)
			}
			if !list.view.Buffer().HasSelection() {
				t.Errorf("%s: no longer selected", c.name)
			}
		})

		// Otherwise the view never has the colour: not when the pointer moves
		// over it, nor for a click that is not quite still, nor when a drag
		// selects.
		colored := 0
		onMain(func() {
			coreglib.BaseObject(list.view).NotifyProperty("css-classes", func() { colored++ })
		})
		if err := clicktest.MiddleClick(x-left+20, y); err != nil {
			t.Fatal(err)
		}
		// The first click after text was dropped is not one for GTK yet.
		if err := clicktest.Click(x-left+40, y); err != nil {
			t.Fatal(err)
		}
		onMain(func() {
			b := list.view.Buffer()
			b.SelectRange(b.StartIter(), b.EndIter())
		})
		if err := clicktest.Drag(x-left, y, y+3); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "nothing selected", func() bool { return !list.view.Buffer().HasSelection() })
		if err := clicktest.Drag(x-left, y, y+25); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "a new selection", func() bool { return list.view.Buffer().HasSelection() })
		onMain(func() {
			if colored != 0 {
				t.Errorf("%s: the text was drawn twice %d times", c.name, colored)
			}
		})
	}
}
