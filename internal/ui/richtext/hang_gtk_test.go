package richtext

import (
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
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
