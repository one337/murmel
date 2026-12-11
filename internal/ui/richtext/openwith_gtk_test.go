package richtext

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/gsignaltest"
)

// TestFitRect: an image scaled to fit a box keeps its aspect ratio and is
// centred, with the free room on the long sides.
func TestFitRect(t *testing.T) {
	for _, tt := range []struct {
		bx, by, bw, bh, w, h float64
		x, y, fw, fh         float64
	}{
		{0, 0, 400, 300, 800, 400, 0, 50, 400, 200},     // wide image: room above and below
		{10, 20, 400, 300, 300, 600, 135, 20, 150, 300}, // tall image: room left and right
		{0, 0, 400, 300, 40, 30, 0, 0, 400, 300},        // small image: scaled up, fills the box
		{5, 5, 400, 300, 0, 30, 5, 5, 0, 0},             // no size: nothing drawn
	} {
		x, y, fw, fh := fitRect(tt.bx, tt.by, tt.bw, tt.bh, tt.w, tt.h)
		if x != tt.x || y != tt.y || fw != tt.fw || fh != tt.fh {
			t.Errorf("%v×%v in (%v,%v %v×%v): (%v,%v %v×%v), want (%v,%v %v×%v)",
				tt.w, tt.h, tt.bx, tt.by, tt.bw, tt.bh, x, y, fw, fh, tt.x, tt.y, tt.fw, tt.fh)
		}
	}
}

// lightboxFixture is a window with an image in the chat's lightbox host.
type lightboxFixture struct {
	win   *adw.Window
	host  *gtk.Overlay
	under *gtk.Box
	img   *gtk.Button
	data  []byte
}

func newLightboxFixture(t *testing.T) *lightboxFixture {
	t.Helper()
	uri, data := bigPNG(t, 64, 40)
	f := &lightboxFixture{data: data}
	onMain(func() {
		f.under = gtk.NewBox(gtk.OrientationVertical, 0)
		box := Build(Parse(`<img src="`+uri+`"/>`), Options{MaxImageWidth: 360, MaxImageHeight: 280, From: "Ben",
			At: time.Date(2026, 12, 10, 10, 7, 0, 0, time.Local)})
		f.under.Append(box)
		f.host = gtk.NewOverlay()
		f.host.AddCSSClass(LightboxHost)
		f.host.SetChild(f.under)
		toasts := adw.NewToastOverlay()
		toasts.SetChild(f.host)
		f.win = adw.NewWindow()
		f.win.SetDefaultSize(500, 400)
		f.win.SetContent(toasts)
		f.win.Present()
		f.img = imageButton(box)
	})
	t.Cleanup(func() { onMain(f.win.Destroy) })
	return f
}

func (f *lightboxFixture) open(t *testing.T) *gtk.Widget {
	t.Helper()
	onMain(func() { f.img.Emit("clicked") })
	waitFor(t, "the lightbox", func() bool { return lightboxOf(f.host) != nil })
	lb := lightboxOf(f.host)
	pic := gtk.BaseWidget(lb.LastChild())
	waitFor(t, "the lightbox laid out", func() bool { return pic.Width() > 0 })
	return lb
}

// clickAround finds the lightbox's click gesture and sends it a press and
// a release at (x, y), as a click there would.
func clickAround(t *testing.T, lb *gtk.Widget, x, y float64) {
	t.Helper()
	var click *gtk.GestureClick
	ctrls := lb.ObserveControllers()
	for i := uint(0); i < ctrls.NItems(); i++ {
		if c, ok := ctrls.Item(i).Cast().(*gtk.GestureClick); ok {
			click = c
		}
	}
	if click == nil {
		t.Error("the lightbox has no click gesture")
		return
	}
	click.Emit("pressed", int32(1), x, y)
	click.Emit("released", int32(1), x, y)
}

// TestGTKLightboxClosesOnClickAround: a click on the black area around the
// image closes the lightbox like Back, with the focus back on the image; a
// click on the image or on the bar at the top does not.
func TestGTKLightboxClosesOnClickAround(t *testing.T) {
	needGTK(t)
	f := newLightboxFixture(t)
	lb := f.open(t)

	type spot struct {
		what  string
		x, y  float64
		close bool
	}
	var spots []spot
	onMain(func() {
		bar := gtk.BaseWidget(lb.FirstChild())
		pic := lb.LastChild().(*gtk.Picture)
		bb, _ := bar.ComputeBounds(lb)
		pb, _ := pic.ComputeBounds(lb)
		ix, iy, iw, ih := fitRect(float64(pb.X()), float64(pb.Y()), float64(pb.Width()), float64(pb.Height()), 64, 40)
		if iw <= 0 || ih <= 0 {
			t.Error("no image area")
			return
		}
		spots = []spot{
			{"the image's centre", ix + iw/2, iy + ih/2, false},
			{"the image's corner", ix + 1, iy + 1, false},
			{"the bar's middle", float64(bb.X() + bb.Width()/2), float64(bb.Y() + bb.Height()/2), false},
			{"the bar's left edge", float64(bb.X()) + 1, float64(bb.Y()) + 1, false},
		}
		// Black room beside or below the image inside the picture, and the
		// margin below the picture.
		if ix-float64(pb.X()) > 2 {
			spots = append(spots, spot{"beside the image", float64(pb.X()) + 1, iy + ih/2, true})
		} else {
			spots = append(spots, spot{"below the image", ix + iw/2, iy + ih + 1, true})
		}
		spots = append(spots, spot{"the margin below the picture", ix + iw/2, float64(lb.Height()) - 2, true})
	})
	if len(spots) == 0 {
		t.FailNow()
	}
	for _, s := range spots {
		onMain(func() { clickAround(t, lb, s.x, s.y) })
		onMain(func() {})
		open := lightboxOf(f.host) != nil
		if open == s.close {
			t.Errorf("a click on %s: lightbox open %v, want %v", s.what, open, !s.close)
		}
		if !s.close {
			continue
		}
		waitFor(t, "the lightbox to close", func() bool { return lightboxOf(f.host) == nil })
		onMain(func() {
			if !f.under.Sensitive() {
				t.Errorf("after a click on %s: the content stays out of reach", s.what)
			}
			if w := f.win.Focus(); w == nil || coreglib.BaseObject(w).Native() != coreglib.BaseObject(f.img).Native() {
				t.Errorf("after a click on %s: the focus is not on the image", s.what)
			}
		})
		lb = f.open(t)
	}

	// Pressed on the image and released around it, or pressed around it
	// and released on it (drags), do not close.
	for _, drag := range []string{"from the image out", "from around onto the image"} {
		onMain(func() {
			var click *gtk.GestureClick
			ctrls := lb.ObserveControllers()
			for i := uint(0); i < ctrls.NItems(); i++ {
				if c, ok := ctrls.Item(i).Cast().(*gtk.GestureClick); ok {
					click = c
				}
			}
			pic := lb.LastChild().(*gtk.Picture)
			pb, _ := pic.ComputeBounds(lb)
			if click == nil {
				t.Error("the lightbox has no click gesture")
				return
			}
			cx, cy := float64(pb.X()+pb.Width()/2), float64(pb.Y()+pb.Height()/2)
			bottom := float64(lb.Height()) - 2
			if drag == "from the image out" {
				click.Emit("pressed", int32(1), cx, cy)
				click.Emit("released", int32(1), cx, bottom)
			} else {
				click.Emit("pressed", int32(1), cx, bottom)
				click.Emit("released", int32(1), cx, cy)
			}
		})
		onMain(func() {})
		if lightboxOf(f.host) == nil {
			t.Errorf("a drag %s: the lightbox closed", drag)
			lb = f.open(t)
		}
	}
}

// openedWith records what Open With… handed to the launcher.
type openedWith struct {
	mu    sync.Mutex
	paths []string
}

func recordOpenWith(t *testing.T, result error) *openedWith {
	rec := &openedWith{}
	real, realDir := launchFile, openedImagesDir
	dir := filepath.Join(t.TempDir(), "cache", "murmel", "images")
	openedImagesDir = func() string { return dir }
	launchFile = func(_ *gtk.Window, path string, done func(error)) {
		rec.mu.Lock()
		rec.paths = append(rec.paths, path)
		rec.mu.Unlock()
		done(result)
	}
	t.Cleanup(func() { launchFile, openedImagesDir = real, realDir })
	return rec
}

func (r *openedWith) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.paths)
}

// TestGTKLightboxOpenWith: Open With… sits between the sender and Save
// Image, named for screen readers; it writes the image as received into
// Murmel's cache folder under the name it would be saved under (readable
// only by the user) and hands that file to the launcher; the same image
// again uses the same file; RemoveOpenedImages deletes the folder.
func TestGTKLightboxOpenWith(t *testing.T) {
	needGTK(t)
	rec := recordOpenWith(t, nil)
	f := newLightboxFixture(t)
	lb := f.open(t)
	var name string
	onMain(func() {
		ow, save := iconButtonNamed(lb, "Open With…"), iconButtonNamed(lb, "Save Image")
		if ow == nil || save == nil {
			t.Error("Open With… or Save Image missing")
			return
		}
		if n := gtk.BaseWidget(ow).NextSibling(); n == nil || coreglib.BaseObject(n).Native() != coreglib.BaseObject(save).Native() {
			t.Error("Open With… is not right before Save Image")
		}
		if ow.IconName() != "send-to-symbolic" {
			t.Errorf("Open With… shows %q, want send-to-symbolic", ow.IconName())
		}
		if ow.ActionName() != "lightbox.open-with" {
			t.Errorf("Open With… runs %q", ow.ActionName())
		}
		name = shownImage{data: f.data, from: "Ben", at: time.Date(2026, 12, 10, 10, 7, 0, 0, time.Local)}.fileName()
		ow.Emit("clicked")
	})
	if t.Failed() {
		t.FailNow()
	}
	waitFor(t, "the launcher", func() bool { return rec.count() == 1 })
	dir := openedImagesDir()
	path := rec.paths[0]
	if filepath.Dir(filepath.Dir(path)) != dir || filepath.Base(path) != name {
		t.Errorf("handed %q, want %q in a folder below %q", path, name, dir)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, f.data) {
		t.Errorf("the file is not the image as received (err %v)", err)
	}
	for _, p := range []struct {
		path string
		mode os.FileMode
	}{{path, 0o600}, {filepath.Dir(path), 0o700}, {dir, 0o700}} {
		if st, err := os.Stat(p.path); err != nil || st.Mode().Perm() != p.mode {
			t.Errorf("%s: mode %v (err %v), want %v", p.path, st.Mode().Perm(), err, p.mode)
		}
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("%d files beside the image, want only the image", len(entries)-1)
	}

	onMain(func() { iconButtonNamed(lightboxOf(f.host), "Open With…").Emit("clicked") })
	waitFor(t, "the launcher again", func() bool { return rec.count() == 2 })
	if rec.paths[1] != path {
		t.Errorf("the same image again: %q, want the same file %q", rec.paths[1], path)
	}
	if lightboxOf(f.host) == nil {
		t.Error("Open With… closed the lightbox")
	}

	RemoveOpenedImages()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("after RemoveOpenedImages the folder is still there (err %v)", err)
	}
}

// TestGTKLightboxOpenWithFailure: when the launcher fails, a toast says
// that the image was not opened; when the user only closes the question
// which app to use, nothing is said.
func TestGTKLightboxOpenWithFailure(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		what  string
		err   error
		toast bool
	}{
		{"closed the question", gsignaltest.DialogDismissed(), false},
		{"failed", gsignaltest.DialogFailed(), true},
	} {
		rec := recordOpenWith(t, tt.err)
		f := newLightboxFixture(t)
		lb := f.open(t)
		onMain(func() { iconButtonNamed(lb, "Open With…").Emit("clicked") })
		waitFor(t, "the launcher", func() bool { return rec.count() == 1 })
		// Runs on the main loop (waitFor calls it there).
		toasted := func() bool { return strings.Contains(textOf(f.win.Content()), "Image not opened") }
		if tt.toast {
			waitFor(t, "the toast", toasted)
			continue
		}
		// Give a toast the time it would need, then check there is none.
		time.Sleep(200 * time.Millisecond)
		var shown bool
		onMain(func() { shown = toasted() })
		if shown {
			t.Errorf("%s: a toast says the image was not opened", tt.what)
		}
	}
}
