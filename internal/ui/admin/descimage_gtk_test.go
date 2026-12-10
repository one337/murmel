package admin

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// richImage is the first image button under w.
func richImage(w gtk.Widgetter) gtk.Widgetter {
	if gtk.BaseWidget(w).HasCSSClass("rich-image-button") {
		return w
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if f := richImage(c); f != nil {
			return f
		}
	}
	return nil
}

// An image in a long description is shown whole in the editor's preview,
// also when the preview scrolls and after scrolling it.
func TestGTKDescriptionPreviewImageKeepsItsSize(t *testing.T) {
	needGTK(t)
	img := image.NewRGBA(image.Rect(0, 0, 600, 400))
	for x := range 600 {
		for y := range 400 {
			img.Set(x, y, color.RGBA{10, 120, 200, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("<p>A line of the channel rules that is long enough to wrap in the preview.</p>", 12)
	html := long + `<img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(buf.Bytes()) + `"/>` + long
	var e *descEditor
	var win *gtk.Window
	onMain(func() {
		e = newDescEditor(html, 0)
		win = gtk.NewWindow()
		win.SetDefaultSize(600, 450)
		win.SetChild(e.root)
		win.Present()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	waitFor(t, "the image in the preview", func() bool {
		f := richImage(e.preview)
		return f != nil && gtk.BaseWidget(f).Mapped()
	})
	time.Sleep(200 * time.Millisecond)
	var pv *gtk.ScrolledWindow
	onMain(func() {
		for p := gtk.BaseWidget(e.preview).Parent(); p != nil && pv == nil; p = gtk.BaseWidget(p).Parent() {
			pv, _ = p.(*gtk.ScrolledWindow)
		}
	})
	if pv == nil {
		t.Fatal("the preview does not scroll")
	}
	check := func(when string) {
		t.Helper()
		var width, avail, w, h, btnW int
		onMain(func() {
			f := richImage(e.preview)
			if b, ok := gtk.BaseWidget(f).ComputeBounds(f); ok {
				width = int(b.Width() + 0.5)
			}
			btnW = gtk.BaseWidget(f).Width()
			p := gtk.BaseWidget(f).FirstChild()
			w, h = gtk.BaseWidget(p).Width(), gtk.BaseWidget(p).Height()
			avail = e.preview.Width()
		})
		// The preview bounds images to 360 px; a narrower preview to its width.
		whole := w > 0 && w == btnW && h >= w*2/3-1 && h <= w*2/3+1
		if !whole || width != min(360, avail) && (width > avail || width < avail-24) {
			t.Errorf("%s: image %d px wide (preview %d px), picture %d×%d; want the whole image at full width", when, width, avail, w, h)
		}
	}
	var scrolls bool
	onMain(func() {
		adj := pv.VAdjustment()
		scrolls = adj.Upper() > adj.PageSize()
	})
	if !scrolls {
		t.Fatal("the preview is not longer than its view")
	}
	check("shown")
	onMain(func() {
		adj := pv.VAdjustment()
		adj.SetValue(adj.Upper())
	})
	time.Sleep(200 * time.Millisecond)
	check("scrolled to the end")
}
