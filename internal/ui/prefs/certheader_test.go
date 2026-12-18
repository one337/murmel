package prefs

import (
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/settings"
)

// shownLabel is the label or button under w that shows text on screen.
func shownText(w gtk.Widgetter, text string) gtk.Widgetter {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if gtk.BaseWidget(c).Mapped() {
			switch c := coreglib.BaseObject(c).Cast().(type) {
			case *gtk.Label:
				if c.Text() == text {
					return c
				}
			case *gtk.Button:
				if c.Label() == text {
					return c
				}
			}
		}
		if f := shownText(c, text); f != nil {
			return f
		}
	}
	return nil
}

// In a narrow window the buttons to create and import certificates stand
// below the text, which gets the full width; in a wide one beside it.
func TestGTKCertificateButtonsBelowTheTextWhenNarrow(t *testing.T) {
	needGTK(t)
	for _, width := range []int{360, 1000} {
		mgr, err := certs.NewManager(certs.WithDataDir(t.TempDir()))
		if err != nil {
			t.Fatal(err)
		}
		var win *adw.Window
		onMain(func() {
			win = adw.NewWindow()
			win.SetDefaultSize(width, 760)
			win.Present()
			New(settings.NewMemory(), mgr, fixedPasswords{}, nil, audiotest.Opener{}, bus.New(nil), nil).Present(win)
		})
		const text = "Servers recognize registered accounts by their certificate. Keep a backup of the ones you use."
		box := func(s string) (x, y, w, h int) {
			c := shownText(win, s)
			if c == nil {
				return 0, 0, 0, 0
			}
			p, ok := gtk.BaseWidget(c).ComputePoint(win, graphene.NewPointAlloc().Init(0, 0))
			if !ok {
				return 0, 0, 0, 0
			}
			return int(p.X()), int(p.Y()), gtk.BaseWidget(c).Width(), gtk.BaseWidget(c).Height()
		}
		settled := func() bool {
			_, ty, tw, th := box(text)
			_, by, bw, _ := box("Import…")
			if width < 500 {
				return tw > 280 && bw > 100 && by >= ty+th
			}
			return tw > 280 && bw > 0 && by < ty+th
		}
		until(t, "the buttons not in their place", settled)
		onMain(func() {
			tx, ty, tw, th := box(text)
			cx, cy, cw, _ := box("Create…")
			ix, iy, iw, _ := box("Import…")
			_, ly, _, _ := box("No certificates yet")
			if cy != iy || ix < cx+cw || cw == 0 {
				t.Errorf("%d px: Create… at %d,%d (%d wide), Import… at %d,%d; want them side by side", width, cx, cy, cw, ix, iy)
			}
			if width < 500 && (ly <= iy || cw != iw || ix+iw > width) {
				t.Errorf("narrow: list at %d, buttons at %d, %d and %d px wide, to %d", ly, iy, cw, iw, ix+iw)
			}
			if width > 500 && cx < tx+tw {
				t.Errorf("wide: the text ends at %d, the buttons start at %d (text %d–%d)", tx+tw, cx, ty, ty+th)
			}
			win.Destroy()
		})
	}
}
