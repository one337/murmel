package channeltree

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/rendertest"
	"github.com/one337/murmel/internal/ui/resources"
)

// The lock's outline follows its shape: eight unblurred 1 px shadows,
// straight and diagonal, in the row's colour, and no disc or padding
// behind the lock.
func TestEmblemOutlineFollowsTheLock(t *testing.T) {
	css, err := os.ReadFile("../../../data/style.css")
	if err != nil {
		t.Fatal(err)
	}
	rules := regexp.MustCompile(`(?s)([^{}]*)\{([^}]*)\}`).FindAllStringSubmatch(string(css), -1)
	var shadow string
	for _, r := range rules {
		sel, body := strings.TrimSpace(r[1]), r[2]
		if !strings.Contains(sel, ".state-emblem") {
			continue
		}
		for _, p := range []string{"background", "padding", "border"} {
			if strings.Contains(body, p) {
				t.Errorf("%s sets %s", sel, p)
			}
		}
		if m := regexp.MustCompile(`-gtk-icon-shadow:\s*([^;]*);`).FindStringSubmatch(body); m != nil {
			if shadow != "" {
				t.Errorf("%s sets a second shadow", sel)
			}
			shadow = m[1]
		}
	}
	var offsets []string
	for _, s := range strings.Split(shadow, ",") {
		f := strings.Fields(s)
		if len(f) != 3 || f[2] != "var(--state-emblem-row)" {
			t.Errorf("shadow %q: want \"<x> <y> var(--state-emblem-row)\" without blur", strings.TrimSpace(s))
			continue
		}
		offsets = append(offsets, f[0]+" "+f[1])
	}
	sort.Strings(offsets)
	want := []string{"-1px -1px", "-1px 0", "-1px 1px", "0 -1px", "0 1px", "1px -1px", "1px 0", "1px 1px"}
	if fmt.Sprint(offsets) != fmt.Sprint(want) {
		t.Errorf("shadow offsets %v, want %v", offsets, want)
	}
}

// rgba is a pixel as drawn.
type rgba [4]byte

func (c rgba) near(d rgba, tol int) bool {
	for i := range c {
		if diff := int(c[i]) - int(d[i]); diff > tol || diff < -tol {
			return false
		}
	}
	return true
}

// The lock's outline is drawn in the colour the row itself is drawn in,
// for every state of the row libadwaita tints: normal, hovered, pressed,
// selected, selected and hovered, selected and pressed, and in an
// unfocused window. A libadwaita that changes its list colours turns this
// red instead of leaving a visible edge around the lock.
func TestGTKEmblemOutlineMatchesTheRow(t *testing.T) {
	needGTK(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b := bus.New(nil)
	var tree *Tree
	var win *gtk.Window
	var pane *gtk.Box
	onMain(func() {
		win = gtk.NewWindow()
		win.SetDefaultSize(360, 600)
		tree = NewTree(ctx, b, win)
		pane = gtk.NewBox(gtk.OrientationVertical, 0)
		pane.AddCSSClass("sidebar-pane")
		pane.Append(tree.Root())
		win.SetChild(pane)
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	b.Emit(connectedEvent(5, 40))
	waitFor(t, "the tree to be built", func() bool { return len(tree.userRows) == 40 })
	var u bus.UserInfo
	onMain(func() { u = tree.model.users[20] })
	u.Muted = true
	b.Emit(bus.UserUpdated{User: u, Changed: bus.UserChangeAudio})
	waitFor(t, "the microphone's lock", func() bool {
		r := tree.userRows[20]
		return r.mic.emblem.Visible() && gtk.BaseWidget(r.mic.emblem).Width() > 0
	})
	// Solid squares instead of the drawn icons: red under the whole unit,
	// blue for the lock. The lock's outline is then a clean 1 px ring
	// around the blue square, corners included, on red.
	red, blue := rgba{255, 0, 0, 255}, rgba{0, 0, 255, 255}
	square := func(c rgba, n int) *gdk.MemoryTexture {
		px := make([]byte, n*n*4)
		for i := 0; i < len(px); i += 4 {
			copy(px[i:], c[:])
		}
		return gdk.NewMemoryTexture(n, n, gdk.MemoryR8G8B8A8, glib.NewBytes(px), uint(n*4))
	}
	onMain(func() {
		mic := tree.userRows[20].mic
		mic.image.SetFromPaintable(square(red, 20))
		mic.image.SetPixelSize(20)
		mic.emblem.SetFromPaintable(square(blue, 9))
	})
	// The app's own stylesheet, as the application loads it.
	resources.Register()
	onMain(func() {
		css := gtk.NewCSSProvider()
		css.LoadFromResource("/io/github/one337/murmel/style.css")
		display := gtk.BaseWidget(win).Display()
		gtk.StyleContextAddProviderForDisplay(display, css, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		t.Cleanup(func() {
			onMain(func() {
				gtk.StyleContextRemoveProviderForDisplay(display, css)
				adw.StyleManagerGetDefault().SetColorScheme(adw.ColorSchemeDefault)
			})
		})
	})
	type state struct {
		name     string
		flags    gtk.StateFlags
		backdrop bool
	}
	var last rgba
	for _, scheme := range []adw.ColorScheme{adw.ColorSchemeForceLight, adw.ColorSchemeForceDark} {
		onMain(func() { adw.StyleManagerGetDefault().SetColorScheme(scheme) })
		for _, st := range []state{
			{"normal", 0, false},
			{"hovered", gtk.StateFlagPrelight, false},
			{"pressed", gtk.StateFlagPrelight | gtk.StateFlagActive, false},
			{"selected", gtk.StateFlagSelected, false},
			{"selected and hovered", gtk.StateFlagSelected | gtk.StateFlagPrelight, false},
			{"selected and pressed", gtk.StateFlagSelected | gtk.StateFlagPrelight | gtk.StateFlagActive, false},
			{"unfocused", 0, true},
			{"unfocused and selected", gtk.StateFlagSelected, true},
		} {
			var row rgba
			var ring, corners []rgba
			var problem string
			// measure runs on the main loop; problems are reported after it.
			measure := func() bool {
				problem = ""
				r := tree.userRows[20]
				// The row is transparent; its colour is the pane's below it.
				pix, ok := rendertest.Draw(pane)
				if !ok {
					problem = "the row drew nothing"
					return false
				}
				unit, ok := gtk.BaseWidget(r.mic.root).ComputeBounds(pane)
				if !ok {
					problem = "no bounds for the microphone"
					return false
				}
				at := func(x, y float32) rgba {
					c, ok := pix.At(int(x), int(y))
					if !ok {
						problem = fmt.Sprintf("pixel %v,%v outside the row %dx%d", x, y, pix.W, pix.H)
					}
					return c
				}
				ux, uy := unit.X(), unit.Y()
				// The gap left of the microphone shows the row's colour.
				row = at(ux-3, uy+10)
				if c := at(ux+14, uy+14); c != blue {
					problem = fmt.Sprintf("lock square drawn as %v", c)
				}
				ring, corners = nil, nil
				for y := float32(9); y <= 19; y++ {
					for x := float32(9); x <= 19; x++ {
						switch {
						case (x == 9 || x == 19) && (y == 9 || y == 19):
							corners = append(corners, at(ux+x, uy+y))
						case x == 9 || x == 19 || y == 9 || y == 19:
							ring = append(ring, at(ux+x, uy+y))
						}
					}
				}
				return problem == ""
			}
			onMain(func() {
				r := tree.userRows[20]
				gtk.BaseWidget(r.root).UnsetStateFlags(gtk.StateFlagPrelight | gtk.StateFlagActive | gtk.StateFlagSelected)
				gtk.BaseWidget(r.root).SetStateFlags(st.flags, false)
				if st.backdrop {
					win.SetStateFlags(gtk.StateFlagBackdrop, false)
				} else {
					win.UnsetStateFlags(gtk.StateFlagBackdrop)
				}
			})
			// Until the row is drawn in its new colour and keeps it:
			// libadwaita fades the sidebar's colour when the window's
			// focus changes (5 s).
			drawn, prev := false, rgba{}
			for deadline := time.Now().Add(5 * time.Second); !drawn && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
				onMain(func() { drawn = measure() && row != last && row == prev })
				prev = row
			}
			if !drawn {
				t.Fatalf("%v, %s: the row not drawn in a new colour (%v; problem %q)", scheme, st.name, row, problem)
			}
			last = row
			// The outline's colour is mixed like libadwaita's tint, which
			// in the light style is not quite opaque (its text colour is
			// translucent): over the row that is exact, over the icon up to
			// 4 % of the icon shows through (19 % tint) where only one
			// shadow covers it, in the four corners.
			var off []rgba
			for _, c := range ring {
				if !c.near(row, 2) {
					off = append(off, c)
				}
			}
			for _, c := range corners {
				if !c.near(row, 12) {
					off = append(off, c)
				}
			}
			if len(ring) != 36 || len(corners) != 4 || len(off) != 0 {
				t.Errorf("%v, %s: %d of %d outline pixels not in the row's colour %v: %v", scheme, st.name,
					len(off), len(ring)+len(corners), row, off)
			}
		}
	}
}
