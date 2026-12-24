package chat

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/richtext"
)

func gridIn(w gtk.Widgetter) *gtk.Grid {
	if g, ok := w.(*gtk.Grid); ok {
		return g
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if g := gridIn(c); g != nil {
			return g
		}
	}
	return nil
}

// A table in a message is as high as its text needs in the space there is,
// in both looks, in a narrow and in a wide window, and makes the window no
// wider.
func TestGTKChatTables(t *testing.T) {
	needGTK(t)
	const small = `<table><tr><th>Day</th><th>Time</th></tr><tr><td>Every Thursday, all are welcome</td><td>eight in the evening</td></tr></table>`
	const wide = `<table><tr><td>Donnerstag</td><td>Mittwochabend</td><td>Deep Rock Galactic with all of our guests</td><td>Donnerstag</td><td>Mittwochabend</td></tr></table>`
	for name, html := range map[string]string{"small": small, "wide": wide} {
		st := rowStyle{kind: rowMessage, sender: "anna", blocks: richtext.Parse(html)}
		for look, build := range map[string]func(width int) *chatRow{
			"classic": func(int) *chatRow { return newRow(st, senderOpts{}) },
			"bubbles": func(width int) *chatRow { return newBubbleRow(st, bubbleOpts{narrow: width < narrowListPx}) },
		} {
			for _, width := range []int{360, 1000} {
				var win *gtk.Window
				var row *chatRow
				onMain(func() {
					row = build(width)
					list := gtk.NewListBox()
					list.Append(row.row)
					view := richtext.NewViewport()
					view.SetChild(list)
					scroll := gtk.NewScrolledWindow()
					scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
					scroll.SetChild(view)
					win = gtk.NewWindow()
					win.SetDefaultSize(width, 600)
					win.SetChild(scroll)
					win.Present()
				})
				t.Cleanup(func() { onMain(win.Destroy) })
				waitUntil(t, "the row", func() bool { return row.row.Height() > 0 })
				settleFrames()
				settleFrames()
				onMain(func() {
					if win.Width() != width {
						t.Errorf("%s %s: the window is %d px wide, want %d", name, look, win.Width(), width)
					}
					g := gridIn(row.row)
					if _, want, _, _ := g.Measure(gtk.OrientationVertical, g.Width()); g.Height() != want {
						t.Errorf("%s %s, %d px: the table is %d px high and %d wide and needs %d", name, look, width, g.Height(), g.Width(), want)
					}
					if len(row.texts) < 4 {
						t.Errorf("%s %s: %d texts, want those of the cells", name, look, len(row.texts))
					}
				})
			}
		}
	}
}

// An image in a table makes the bubble one with an image.
func TestGTKChatTableWithAnImage(t *testing.T) {
	needGTK(t)
	onMain(func() {
		for html, want := range map[string]bool{
			`<table><tr><td>a</td><td>b</td></tr></table>`:                                               false,
			`<table><tr><td>a</td><td><img src="data:image/png;base64,iVBORw0KGgo="/></td></tr></table>`: true,
		} {
			r := newBubbleRow(rowStyle{kind: rowMessage, sender: "anna", blocks: richtext.Parse(html)}, bubbleOpts{})
			if got := hasClassIn(r.row, "image-bubble"); got != want {
				t.Errorf("%s: an image bubble: %v, want %v", html, got, want)
			}
		}
	})
}

func hasClassIn(w gtk.Widgetter, class string) bool {
	if gtk.BaseWidget(w).HasCSSClass(class) {
		return true
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if hasClassIn(c, class) {
			return true
		}
	}
	return false
}
