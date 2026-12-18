package chat

import (
	"bytes"
	"image"
	"image/color/palette"
	"image/gif"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/atspitest"
)

// gifData is a w×h GIF in one colour.
func gifData(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.Encode(&buf, image.NewPaletted(image.Rect(0, 0, w, h), palette.Plan9), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// removeButton is the button that removes the attached image.
func removeButton(c *composer) *gtk.Button {
	b, _ := findWidget(c.attachment, func(w gtk.Widgetter) bool { _, ok := w.(*gtk.Button); return ok }).(*gtk.Button)
	return b
}

// spanIn is where w starts and ends in root, horizontally and vertically.
func spanIn(t *testing.T, w, root gtk.Widgetter) (x1, x2, y1, y2 int) {
	t.Helper()
	p, ok := gtk.BaseWidget(w).ComputePoint(root, graphene.NewPointAlloc().Init(0, 0))
	if !ok {
		t.Errorf("%T is not in the window", w)
		return
	}
	x1, y1 = int(p.X()), int(p.Y())
	return x1, x1 + gtk.BaseWidget(w).Width(), y1, y1 + gtk.BaseWidget(w).Height()
}

// The preview of an attached image is small whatever the image's own size,
// in narrow and wide windows; the note stands beside it, the remove button
// at the end of the row, and the text stays visible below them.
func TestGTKImagePreviewStaysSmall(t *testing.T) {
	needGTK(t)
	images := []struct {
		name, mime string
		data       []byte
		note       bool
	}{
		{"large", "image/png", pngData(t, 2400, 1600), true},
		{"wide", "image/png", pngData(t, 1500, 20), false},
		{"tall", "image/png", pngData(t, 20, 990), false},
		{"tiny", "image/png", pngData(t, 4, 4), false},
		{"GIF", "image/gif", gifData(t, 900, 600), false},
	}
	for _, width := range []int{360, 1280} {
		v, _, _, win := lockWindow(t, width, perms(textAllowed), perms(textAllowed))
		c := v.channel.composer
		onMain(func() { c.buffer.SetText("look at this") })
		waitUntil(t, "the field laid out", func() bool { return c.view.Height() > 0 })
		var lineH int
		onMain(func() { lineH = c.view.Height() })
		for _, img := range images {
			onMain(func() { c.setImage("", nil) })
			paste(c, gdk.NewContentProviderForBytes(img.mime, glib.NewBytes(img.data)))
			waitUntil(t, "the preview", func() bool {
				return c.image != "" && c.thumb.Width() > 0 && removeButton(c).Width() > 0 && c.imageNote.Visible() == img.note
			})
			settleFrames()
			onMain(func() {
				if w, h := c.thumb.Width(), c.thumb.Height(); w != thumbSize || h != thumbSize {
					t.Errorf("%s at %d px: the preview is %d×%d, want %d×%d", img.name, width, w, h, thumbSize, thumbSize)
				}
				side := thumbSize * c.root.ScaleFactor()
				if p := c.thumb.Paintable(); p == nil || p.IntrinsicWidth() != side || p.IntrinsicHeight() != side {
					t.Errorf("%s at %d px: the preview is not made at %d px", img.name, width, side)
				}
				if w := win.Width(); w > width {
					t.Errorf("%s: the window grew from %d to %d px", img.name, width, w)
				}
				_, thumbEnd, thumbTop, thumbBottom := spanIn(t, c.thumb, c.frame)
				x1, x2, y1, y2 := spanIn(t, removeButton(c), c.frame)
				if x1 < thumbEnd || c.frame.Width()-x2 > 12 || x2 > c.frame.Width() {
					t.Errorf("%s at %d px: the button is at %d–%d of %d px, want it at the end, beside the image (ends at %d)",
						img.name, width, x1, x2, c.frame.Width(), thumbEnd)
				}
				if d := (y1 + y2) - (thumbTop + thumbBottom); d < -2 || d > 2 {
					t.Errorf("%s at %d px: the button (%d–%d) is not level with the image (%d–%d)", img.name, width, y1, y2, thumbTop, thumbBottom)
				}
				if img.note {
					n1, n2, _, _ := spanIn(t, c.imageNote, c.frame)
					if n1 < thumbEnd || n2 > x1 {
						t.Errorf("%s at %d px: the note is at %d–%d, want it between the image (%d) and the button (%d)", img.name, width, n1, n2, thumbEnd, x1)
					}
				}
				_, _, textTop, textBottom := spanIn(t, c.view, c.frame)
				_, _, _, rowBottom := spanIn(t, c.attachment, c.frame)
				if c.view.Height() < lineH || textTop < rowBottom || textBottom > c.frame.Height() {
					t.Errorf("%s at %d px: the text is at %d–%d (%d px before), below the image row (%d) in %d px", img.name, width,
						textTop, textBottom, lineH, rowBottom, c.frame.Height())
				}
			})
		}
	}
}

// Shift+Tab leads from the text to the remove button; it takes away the
// image, its preview and its note, and the text gets the focus and stays.
func TestGTKRemoveButtonRemovesTheImage(t *testing.T) {
	needGTK(t)
	v, _, _, win := lockWindow(t, 600, perms(textAllowed), perms(textAllowed))
	c := v.channel.composer
	onMain(func() { c.buffer.SetText("look at this") })
	pasteLargeImage(t, c)
	// Tab follows the widgets' positions: the row must be laid out.
	waitUntil(t, "the focus in the text, the row laid out", func() bool {
		return focusOn(win, c.view) && removeButton(c).Width() > 0 && c.attachment.Height() >= thumbSize
	})
	settleFrames()
	onMain(func() {
		// The scrolled field around the text is a stop of its own.
		for i := 0; i < 2 && !focusOn(win, removeButton(c)); i++ {
			moveFocus(win, false)
		}
		if !focusOn(win, removeButton(c)) {
			t.Errorf("Shift+Tab in the text leads to %T, want the remove button", win.Focus())
			return
		}
		removeButton(c).Activate()
	})
	waitUntil(t, "the image removed", func() bool { return c.image == "" && !c.attachment.Visible() })
	onMain(func() {
		if c.thumb.Paintable() != nil || c.imageNote.Text() != "" {
			t.Errorf("preview left %v, note %q", c.thumb.Paintable() != nil, c.imageNote.Text())
		}
		if !focusOn(win, c.view) {
			t.Errorf("focus on %T, want the text", win.Focus())
		}
	})
	if s := fieldText(c); s != "look at this" {
		t.Errorf("text %q", s)
	}
}

// Screen readers hear what the button does; asked over AT-SPI.
func TestGTKRemoveButtonIsNamedOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKRemoveButtonIsNamedOverATSPI") {
		return
	}
	_, c := attachChat(t)
	root := atspitest.Root(t)
	pasteLargeImage(t, c)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		for _, n := range root.Find("button", "Remove image") {
			if n.Showing() {
				return
			}
		}
	}
	t.Fatal("no button named “Remove image” is shown")
}
