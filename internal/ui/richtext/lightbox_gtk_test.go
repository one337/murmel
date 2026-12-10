package richtext

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/clock"
)

func bigPNG(t *testing.T, w, h int) (string, []byte) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		for y := range h {
			img.Set(x, y, color.RGBA{40, 120, 200, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), buf.Bytes()
}

// TestGTKImageNeverWiderThanItsSpace: an image keeps its bounds where
// there is room and shrinks with its aspect ratio where there is less.
func TestGTKImageNeverWiderThanItsSpace(t *testing.T) {
	needGTK(t)
	uri, _ := bigPNG(t, 800, 500)
	for _, tt := range []struct{ window, wantW int }{
		{600, 360}, // bounds 360×280: Fit gives 360 wide
		{200, 200},
	} {
		var win *gtk.Window
		var btn, pic *gtk.Widget
		onMain(func() {
			win = gtk.NewWindow()
			box := Build(Parse(`<img src="`+uri+`"/>`), Options{MaxImageWidth: 360, MaxImageHeight: 280})
			// As in the chat: a list that scrolls vertically, so the
			// window's height does not limit the image.
			scroll := gtk.NewScrolledWindow()
			scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
			scroll.SetChild(box)
			scroll.SetSizeRequest(tt.window, 300)
			win.SetChild(scroll)
			win.SetDefaultSize(tt.window, 400)
			win.Present()
			b := imageButton(box)
			btn, pic = gtk.BaseWidget(b), gtk.BaseWidget(b.Child())
		})
		waitFor(t, "the image's size", func() bool { return pic.Width() > 0 })
		// The button is the image's room; the picture keeps the aspect
		// ratio inside it (the button's padding comes from Murmel's style
		// sheet, not loaded here).
		var bw, pw, ph int
		onMain(func() {
			// Width() is the content box; the bounds include padding.
			if b, ok := btn.ComputeBounds(btn); ok {
				bw = int(b.Width())
			}
			pw, ph = pic.Width(), pic.Height()
		})
		if bw != tt.wantW {
			t.Errorf("in %d px: image button %d wide, want %d", tt.window, bw, tt.wantW)
		}
		if want := pw * 500 / 800; ph < want-1 || ph > want+1 {
			t.Errorf("in %d px: picture %d×%d, aspect ratio lost", tt.window, pw, ph)
		}
		onMain(win.Destroy)
	}
}

// savedImage records what the save dialog was asked to write.
type savedImage struct {
	mu    sync.Mutex
	names []string
	data  [][]byte
}

func recordSaves(t *testing.T) *savedImage {
	rec := &savedImage{}
	real := saveFile
	saveFile = func(_ gtk.Widgetter, name string, data []byte, _ func(error)) {
		rec.mu.Lock()
		rec.names = append(rec.names, name)
		rec.data = append(rec.data, data)
		rec.mu.Unlock()
	}
	t.Cleanup(func() { saveFile = real })
	return rec
}

func lightboxOf(host *gtk.Overlay) *gtk.Widget {
	for c := host.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if gtk.BaseWidget(c).HasCSSClass("lightbox") {
			return gtk.BaseWidget(c)
		}
	}
	return nil
}

func iconButtonNamed(w gtk.Widgetter, tooltip string) *gtk.Button {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if b, ok := coreglib.BaseObject(c).Cast().(*gtk.Button); ok && b.TooltipText() == tooltip {
			return b
		}
		if b := iconButtonNamed(c, tooltip); b != nil {
			return b
		}
	}
	return nil
}

// TestGTKLightbox: clicking an image opens it over the window's whole
// content, which is out of reach meanwhile; the focus starts on Back and
// returns to the image; Escape and Ctrl+S are bound to closing and saving,
// and saving offers the image's own data under a name with sender, time
// and the format's extension.
func TestGTKLightbox(t *testing.T) {
	needGTK(t)
	rec := recordSaves(t)
	uri, data := bigPNG(t, 64, 40)
	at := time.Date(2026, 12, 10, 10, 7, 0, 0, time.Local)
	var win *adw.Window
	var host *gtk.Overlay
	var under *gtk.Box
	var img *gtk.Button
	onMain(func() {
		under = gtk.NewBox(gtk.OrientationVertical, 0)
		under.Append(gtk.NewButtonWithLabel("elsewhere"))
		box := Build(Parse(`<img src="`+uri+`"/>`), Options{MaxImageWidth: 360, MaxImageHeight: 280, From: "Ben", At: at})
		under.Append(box)
		host = gtk.NewOverlay()
		host.AddCSSClass(LightboxHost)
		host.SetChild(under)
		toasts := adw.NewToastOverlay()
		toasts.SetChild(host)
		win = adw.NewWindow()
		win.SetDefaultSize(500, 400)
		win.SetContent(toasts)
		win.Present()
		img = imageButton(box)
	})
	t.Cleanup(func() { onMain(win.Destroy) })

	open := func() {
		t.Helper()
		onMain(func() { img.Emit("clicked") })
		waitFor(t, "the lightbox", func() bool { return lightboxOf(host) != nil })
		onMain(func() {
			if under.Sensitive() {
				t.Error("the content under the lightbox can still be reached")
			}
			b, ok := coreglib.BaseObject(win.Focus()).Cast().(*gtk.Button)
			if win.Focus() == nil || !ok || b.TooltipText() != "Back" {
				t.Error("the focus is not on Back")
			}
		})
	}
	closed := func(how string) {
		t.Helper()
		waitFor(t, "the lightbox to close ("+how+")", func() bool { return lightboxOf(host) == nil })
		onMain(func() {
			if !under.Sensitive() {
				t.Errorf("%s: the content stays out of reach", how)
			}
			if f := win.Focus(); f == nil || coreglib.BaseObject(f).Native() != coreglib.BaseObject(img).Native() {
				t.Errorf("%s: the focus did not return to the image", how)
			}
		})
	}

	open()
	var nameLabel, timeLabel *gtk.Label
	onMain(func() {
		lb := lightboxOf(host)
		if !strings.Contains(textOf(lb), "Ben") {
			t.Error("the lightbox does not name the sender")
		}
		back, save := iconButtonNamed(lb, "Back"), iconButtonNamed(lb, "Save Image")
		if back == nil || save == nil {
			t.Fatal("Back or Save Image missing")
		}
		// Back at the top left, then the sender and the time on two
		// lines, Save Image at the end.
		same := func(a, b gtk.Widgetter) bool {
			return a != nil && b != nil && coreglib.BaseObject(a).Native() == coreglib.BaseObject(b).Native()
		}
		bar := gtk.BaseWidget(back.Parent())
		if !same(bar.FirstChild(), back) || !same(bar.LastChild(), save) {
			t.Error("Back is not first or Save Image not last in the bar")
		}
		var lines []string
		var labels []*gtk.Label
		for c := gtk.BaseWidget(gtk.BaseWidget(back).NextSibling()).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			if l, ok := coreglib.BaseObject(c).Cast().(*gtk.Label); ok {
				lines = append(lines, l.Text())
				labels = append(labels, l)
			}
		}
		if want := []string{"Ben", clock.Time(at)}; strings.Join(lines, "|") != strings.Join(want, "|") {
			t.Errorf("beside Back %q, want the sender and the time on two lines %q", lines, want)
		} else {
			nameLabel, timeLabel = labels[0], labels[1]
		}
		keys := map[string]string{}
		ctrls := lb.ObserveControllers()
		for i := uint(0); i < ctrls.NItems(); i++ {
			if sc, ok := ctrls.Item(i).Cast().(*gtk.ShortcutController); ok {
				for j := uint(0); j < sc.NItems(); j++ {
					s := sc.Item(j).Cast().(*gtk.Shortcut)
					if a, ok := s.Action().(*gtk.NamedAction); ok {
						keys[gtk.BaseShortcutTrigger(s.Trigger()).String()] = a.ActionName()
					}
				}
			}
		}
		if keys["Escape"] != "lightbox.close" || keys["<Control>s"] != "lightbox.save" {
			t.Errorf("keys %v, want Escape → lightbox.close, <Control>s → lightbox.save", keys)
		}
		iconButtonNamed(lb, "Save Image").Emit("clicked")
		lb.ActivateAction("lightbox.save", nil) // what Ctrl+S runs
	})
	// The time is on a line below the sender (measured once laid out).
	if nameLabel != nil {
		waitFor(t, "the sender and the time laid out", func() bool { return nameLabel.Height() > 0 && timeLabel.Height() > 0 })
		onMain(func() {
			bar := gtk.BaseWidget(nameLabel.Parent())
			name, ok1 := nameLabel.ComputeBounds(bar)
			tm, ok2 := timeLabel.ComputeBounds(bar)
			if !ok1 || !ok2 || tm.Y() < name.Y()+name.Height()-0.5 {
				t.Error("the time is not on a line below the sender")
			}
		})
	}
	rec.mu.Lock()
	if len(rec.names) != 2 {
		t.Errorf("saved %d times, want 2", len(rec.names))
	}
	for i, name := range rec.names {
		if !strings.HasPrefix(name, "Image from Ben 2026-12-10 10-07-00") || !strings.HasSuffix(name, ".png") {
			t.Errorf("suggested name %q", name)
		}
		if !bytes.Equal(rec.data[i], data) {
			t.Error("the saved data is not the image as received")
		}
	}
	rec.mu.Unlock()

	onMain(func() { lightboxOf(host).ActivateAction("lightbox.close", nil) }) // what Escape runs
	closed("Escape")

	open()
	var finalized atomic.Int32
	onMain(func() {
		lb := lightboxOf(host)
		coreglib.WeakRefObject(lb, func() { finalized.Add(1) })
		var walk func(w gtk.Widgetter)
		walk = func(w gtk.Widgetter) {
			if p, ok := coreglib.BaseObject(w).Cast().(*gtk.Picture); ok {
				coreglib.WeakRefObject(p, func() { finalized.Add(1) })
			}
			for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
				walk(c)
			}
		}
		walk(lb)
		iconButtonNamed(lb, "Back").Emit("clicked")
	})
	closed("Back")
	// The closed lightbox and its full-size picture are freed.
	start := time.Now()
	for finalized.Load() < 2 {
		if time.Since(start) >= leakDeadline {
			t.Fatalf("%d of 2 (lightbox, picture) freed %v after closing", finalized.Load(), leakDeadline)
		}
		runtime.GC()
		time.Sleep(20 * time.Millisecond)
		onMain(func() {})
	}
}

func textOf(w gtk.Widgetter) string {
	var b strings.Builder
	if l, ok := coreglib.BaseObject(w).Cast().(*gtk.Label); ok {
		b.WriteString(l.Text())
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		b.WriteString(textOf(c))
	}
	return b.String()
}
