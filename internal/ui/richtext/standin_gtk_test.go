package richtext

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// standIns are the stand-ins for images in w.
func standIns(w gtk.Widgetter) []*gtk.Box {
	var out []*gtk.Box
	if b, ok := gtk.BaseWidget(w).Cast().(*gtk.Box); ok && b.HasCSSClass("image-placeholder") {
		out = append(out, b)
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		out = append(out, standIns(c)...)
	}
	return out
}

func labelsIn(w gtk.Widgetter) []string {
	var out []string
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if l, ok := gtk.BaseWidget(c).Cast().(*gtk.Label); ok {
			out = append(out, l.Text())
		}
	}
	return out
}

// Every image that is not shown has a stand-in of the same width that says
// why, and gets narrower with the window. Only one on the web has a button.
func TestGTKStandInsForImages(t *testing.T) {
	needGTK(t)
	embedded := func(kind string, data []byte) string {
		return `<img src="data:image/` + kind + `;base64,` + base64.StdEncoding.EncodeToString(data) + `"/>`
	}
	small := embedded("png", pngOf(t, 4, 4))
	html := `text<img src="https://a-host-with-a-really-long-name.pictures.example.org/a.png" width="5" height="90000"/>` +
		`<img src="file:///a.png"/>` + embedded("svg+xml", []byte("<svg/>")) + embedded("png", pngOf(t, 3000, 2)) + strings.Repeat(small, 5)
	var win *gtk.Window
	var root gtk.Widgetter
	onMain(func() {
		sheet := gtk.NewCSSProvider()
		sheet.LoadFromPath("../../../data/style.css")
		display := gdk.DisplayGetDefault()
		gtk.StyleContextAddProviderForDisplay(display, sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		t.Cleanup(func() { onMain(func() { gtk.StyleContextRemoveProviderForDisplay(display, sheet) }) })
		root = Build(Parse(html), Options{})
		scroll := gtk.NewScrolledWindow()
		scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
		scroll.SetChild(root)
		win = gtk.NewWindow()
		win.SetDefaultSize(700, 400)
		win.SetChild(scroll)
		win.Present()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	widths := func() (out []int) {
		for _, s := range standIns(root) {
			out = append(out, s.Width()+2*standInEdge)
			if w := gtk.BaseWidget(s.Parent()).Width(); w > standInWidth {
				t.Errorf("a stand-in is centered in %d px", w)
			}
			if s.Height() > 400 {
				t.Errorf("a stand-in is %d px high", s.Height())
			}
		}
		return out
	}
	var got []int
	all := func(w int) []int { return []int{w, w, w, w} }
	waitFor(t, "the stand-ins", func() bool { got = widths(); return len(got) == 4 && got[0] > 2*standInEdge })
	if !reflect.DeepEqual(got, all(standInWidth)) {
		t.Errorf("widths %v, want all %d", got, standInWidth)
	}
	onMain(func() {
		var titles []string
		buttons := 0
		for _, s := range standIns(root) {
			titles = append(titles, labelsIn(s)[0])
			if buttonLabelled(s, "Open in Browser") != nil {
				buttons++
			}
		}
		if want := []string{"Murmel does not load images from the web.", "Murmel does not load images from the web.",
			"Murmel cannot show this image format.", "Murmel does not show images this large."}; !reflect.DeepEqual(titles, want) {
			t.Errorf("titles %q, want %q", titles, want)
		}
		if buttons != 1 {
			t.Errorf("%d buttons to open an image, want 1", buttons)
		}
		win.SetDefaultSize(260, 400)
	})
	waitFor(t, "a narrow window", func() bool { got = widths(); return got[0] == 260 })
	if !reflect.DeepEqual(got, all(260)) {
		t.Errorf("widths %v in a narrow window", got)
	}
}

// A stand-in is no higher in a high window.
func TestGTKStandInKeepsItsHeight(t *testing.T) {
	needGTK(t)
	var win *gtk.Window
	var root gtk.Widgetter
	onMain(func() {
		root = Build(Parse(`text<img src="https://example.org/a.png"/>text`), Options{})
		win = gtk.NewWindow()
		win.SetDefaultSize(400, 900)
		win.SetChild(root)
		win.Present()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	height := 0
	waitFor(t, "the stand-in", func() bool { height = standIns(root)[0].Height(); return height > 0 })
	if height > 250 {
		t.Errorf("the stand-in is %d px high", height)
	}
}

// Images beyond the ones shown say so, and there is an end to stand-ins.
func TestGTKStandInsHaveAnEnd(t *testing.T) {
	needGTK(t)
	small := `<img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngOf(t, 4, 4)) + `"/>`
	onMain(func() {
		s := standIns(Build(Parse(strings.Repeat(small, maxImagesPerMessage+2)), Options{}))
		if len(s) != 2 || labelsIn(s[0])[0] != "Murmel shows only the first 8 images." {
			t.Errorf("%d stand-ins beyond the images shown", len(s))
		}
		root := Build(Parse(strings.Repeat(`<img src="https://example.org/a.png"/>`, 200)), Options{})
		if n := len(standIns(root)); n != maxStandIns {
			t.Errorf("%d stand-ins, want %d", n, maxStandIns)
		}
		if l := labelsIn(gtk.BaseWidget(root).Cast().(gtk.Widgetter)); len(l) != 200-maxStandIns || l[0] != "Image not shown" {
			t.Errorf("%d more images are named", len(l))
		}
	})
}

// The button opens the image in the browser; its tooltip has the whole
// address. A table shown in the editor has no button.
func TestGTKStandInOpensTheBrowser(t *testing.T) {
	needGTK(t)
	rec := recordLaunches(t)
	const addr = "https://example.org/a/picture.png?size=2"
	var win *adw.Window
	onMain(func() {
		root := Build(Parse(`<img src="`+addr+`"/>`), Options{})
		win = adw.NewWindow()
		win.SetContent(root)
		win.Present()
		b := buttonLabelled(root, "Open in Browser")
		if b == nil {
			t.Error("no button")
			return
		}
		if b.TooltipText() != addr {
			t.Errorf("tooltip %q", b.TooltipText())
		}
		if len(rec.all()) != 0 {
			t.Error("opened without a click")
		}
		b.Emit("clicked")
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	if got := rec.all(); !reflect.DeepEqual(got, []string{addr}) {
		t.Errorf("opened %q", got)
	}
	onMain(func() {
		table := Parse(`<table><tr><td><img src="` + addr + `"/></td><td>b</td></tr></table>`)[0].Table
		v := ShowTable(table, Options{})
		if len(standIns(v.Widget)) != 1 || buttonLabelled(v.Widget, "Open in Browser") != nil {
			t.Error("a table in the editor has no stand-in or one with a button")
		}
	})
}
