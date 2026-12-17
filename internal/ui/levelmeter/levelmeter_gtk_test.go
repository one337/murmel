package levelmeter

import (
	"fmt"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/testguard"
	"github.com/one337/murmel/internal/ui/rendertest"
)

// The GTK tests need GTK and a display. tools/verify.sh runs them under
// xvfb-run with MURMEL_GTK_TESTS=1 in a throwaway HOME; without it they
// are skipped, so a plain `go test` never opens a display.

var gtkReady bool

// GTK must run on the main thread: TestMain keeps it there and runs the
// GLib main loop while the tests run on other goroutines.
func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	testguard.Check()
	audiotest.Install()
	if os.Getenv("MURMEL_GTK_TESTS") == "" || !gtk.InitCheck() {
		os.Exit(audiotest.Done(m.Run()))
	}
	adw.Init()
	// Events run on the main loop, as in the app (package ui sees to it).
	bus.SetMainLoop(func(f func() bool) { glib.IdleAdd(f) })
	gtkReady = true
	loop := glib.NewMainLoop(nil, false)
	code := 0
	go func() {
		code = m.Run()
		glib.IdleAdd(func() bool { loop.Quit(); return false })
	}()
	loop.Run()
	os.Exit(audiotest.Done(code))
}

func needGTK(t *testing.T) {
	t.Helper()
	if gtkReady {
		return
	}
	if os.Getenv("CI") != "" {
		t.Fatal("GTK test cannot run in CI: GTK did not start (tools/verify.sh runs it under xvfb-run with MURMEL_GTK_TESTS=1)")
	}
	t.Skip("needs GTK and a display: run with MURMEL_GTK_TESTS=1 under xvfb-run (tools/verify.sh)")
}

func onMain(f func()) {
	done := make(chan struct{})
	glib.IdleAdd(func() bool { f(); close(done); return false })
	<-done
}

// colours sets libadwaita's colour variables for the test (above the
// theme) and loads Murmel's style sheet; the returned function removes
// both again.
func colours(t *testing.T, css string) func() {
	t.Helper()
	display := gdk.DisplayGetDefault()
	app := gtk.NewCSSProvider()
	app.LoadFromPath("../../../data/style.css")
	gtk.StyleContextAddProviderForDisplay(display, app, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
	vars := gtk.NewCSSProvider()
	vars.LoadFromString(css)
	gtk.StyleContextAddProviderForDisplay(display, vars, gtk.STYLE_PROVIDER_PRIORITY_USER)
	return func() {
		gtk.StyleContextRemoveProviderForDisplay(display, vars)
		gtk.StyleContextRemoveProviderForDisplay(display, app)
	}
}

func near(c [4]byte, r, g, b byte) bool { return within(c, r, g, b, 3) }

// within allows tol per channel (anti-aliased edges blend a little).
func within(c [4]byte, r, g, b byte, tol int) bool {
	d := func(a, b byte) int { return max(int(a)-int(b), int(b)-int(a)) }
	return d(c[0], r) <= tol && d(c[1], g) <= tol && d(c[2], b) <= tol
}

// TestGTKMeterPaintsWithStyleColours: the threshold handle has the accent
// colour, the level above the threshold the success colour and the clip
// zone the error colour, all from the style (not fixed values).
func TestGTKMeterPaintsWithStyleColours(t *testing.T) {
	needGTK(t)
	var m *Meter
	var win *gtk.Window
	var undo func()
	onMain(func() {
		undo = colours(t, `:root { --accent-bg-color: rgb(0,200,0); --success-bg-color: rgb(200,0,200);
			--error-bg-color: rgb(0,0,200); --view-bg-color: rgb(250,250,0); }`)
		m = New(settings.NewMemory(), bus.New(nil), audiotest.Opener{})
		win = gtk.NewWindow()
		win.SetDefaultSize(400, 120)
		win.SetChild(m.Root())
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy(); undo() }) })
	deadline := time.Now().Add(5 * time.Second)
	for {
		var w int
		onMain(func() { w = m.area.Width() })
		if w > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the meter got no size")
		}
		time.Sleep(20 * time.Millisecond)
	}
	onMain(func() {
		m.threshold, m.level, m.peak = 0.5, 0.99, 0
		m.area.QueueDraw()
	})
	// The drawing is taken from the widget's last frame.
	time.Sleep(200 * time.Millisecond)
	onMain(func() {
		pix, ok := rendertest.Draw(m.area)
		if !ok {
			t.Error("the meter draws nothing")
			return
		}
		left, tw := m.track()
		mid := pix.H / 2
		at := func(f float64, dy int) [4]byte {
			c, _ := pix.At(int(left+tw*f), mid+dy)
			return c
		}
		if c := at(0.5, 0); !near(c, 0, 200, 0) {
			t.Errorf("handle %v, want the accent colour", c)
		}
		if c := at(0.5, int(knobRadius)-1); !within(c, 250, 250, 0, 20) {
			t.Errorf("handle edge %v, want the view background", c)
		}
		if c := at(0.75, 0); !near(c, 200, 0, 200) {
			t.Errorf("level above the threshold %v, want the success colour", c)
		}
		if c := at(0.975, 0); !near(c, 0, 0, 200) {
			t.Errorf("clip zone %v, want the error colour", c)
		}
	})
}

// refusing is a sound system without a usable microphone: refused as not
// allowed (a Snap without audio-record) or simply missing.
type refusing struct {
	audiotest.Opener
	notAllowed bool
	asked      *atomic.Int32 // counts the attempts
	allowed    *atomic.Bool  // once set, the microphone works
}

func (r refusing) Open(q device.Request) (device.Stream, error) {
	if r.asked != nil {
		r.asked.Add(1)
	}
	if r.allowed != nil && r.allowed.Load() {
		return r.Opener.Open(q)
	}
	if r.notAllowed {
		return nil, fmt.Errorf("%w (%w)", device.ErrCaptureNotAllowed, device.ErrCapture)
	}
	return nil, fmt.Errorf("%w: open: no such source", device.ErrCapture)
}

// Without a microphone the test shows why instead of a level: a
// microphone Murmel may not use says so, like the hint at the microphone
// button.
func TestGTKMeterSaysWhyThereIsNoLevel(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name       string
		notAllowed bool
		want       string
	}{
		{"missing", false, "No microphone"},
		{"not allowed", true, "Microphone Not Allowed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var m *Meter
			var win *gtk.Window
			onMain(func() {
				m = New(settings.NewMemory(), bus.New(nil), refusing{notAllowed: tt.notAllowed})
				win = gtk.NewWindow()
				win.SetChild(m.Root())
				win.Present()
			})
			t.Cleanup(func() { onMain(func() { win.Destroy() }) })
			var got string
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				onMain(func() { got = m.state.Text() })
				if got == tt.want {
					return
				}
			}
			t.Fatalf("the meter says %q, want %q", got, tt.want)
		})
	}
}

// A microphone that is not allowed is asked for once while the meter
// shows, not again and again (in a Snap every attempt asks snapctl).
func TestGTKMeterDoesNotAskAgainWhenNotAllowed(t *testing.T) {
	needGTK(t)
	var asked atomic.Int32
	var m *Meter
	var win *gtk.Window
	onMain(func() {
		m = New(settings.NewMemory(), bus.New(nil), refusing{notAllowed: true, asked: &asked})
		win = gtk.NewWindow()
		win.SetChild(m.Root())
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	for deadline := time.Now().Add(5 * time.Second); asked.Load() == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the microphone was never asked for")
		}
	}
	time.Sleep(4 * busQuiet)
	if n := asked.Load(); n != 1 {
		t.Errorf("asked %d times while the meter showed, want once", n)
	}
	// Shown anew, it asks once more (the user may have allowed it).
	onMain(func() { m.Root().SetVisible(false); m.Root().SetVisible(true) })
	for deadline := time.Now().Add(5 * time.Second); asked.Load() < 2; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not asked again when shown anew")
		}
	}
}

// The meter tells whoever shows the way to allow the microphone when it is
// not allowed; that is over as soon as the microphone was allowed (it asks
// again without being shown anew), or the voice engine's levels arrive. A
// missing microphone is no such case.
func TestGTKMeterTellsWhenNotAllowed(t *testing.T) {
	needGTK(t)
	meter := func(t *testing.T, audio device.Opener) (*bus.Bus, *atomic.Int32, *[]bool) {
		t.Helper()
		b := bus.New(nil)
		t.Cleanup(b.Close)
		var asked atomic.Int32
		told := &[]bool{}
		if r, ok := audio.(refusing); ok {
			r.asked = &asked
			audio = r
		}
		var win *gtk.Window
		onMain(func() {
			m := New(settings.NewMemory(), b, audio)
			m.OnNotAllowed(func(notAllowed bool) { *told = append(*told, notAllowed) })
			win = gtk.NewWindow()
			win.SetChild(m.Root())
			win.Present()
		})
		t.Cleanup(func() { onMain(func() { win.Destroy() }) })
		return b, &asked, told
	}
	wait := func(t *testing.T, told *[]bool, want bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			var got []bool
			onMain(func() { got = append(got, *told...) })
			if len(got) > 0 && got[len(got)-1] == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("told %v, want %v last", got, want)
			}
		}
	}
	t.Run("allowed later", func(t *testing.T) {
		var allowed atomic.Bool
		b, asked, told := meter(t, refusing{notAllowed: true, allowed: &allowed})
		wait(t, told, true)
		allowed.Store(true)
		b.Emit(bus.AudioPermissionGranted{})
		wait(t, told, false)
		if n := asked.Load(); n != 2 {
			t.Errorf("asked %d times, want 2", n)
		}
	})
	t.Run("engine levels", func(t *testing.T) {
		b, _, told := meter(t, refusing{notAllowed: true})
		wait(t, told, true)
		b.Emit(bus.InputLevel{LevelDB: -30})
		wait(t, told, false)
	})
	t.Run("missing", func(t *testing.T) {
		_, asked, told := meter(t, refusing{})
		wait(t, told, false)
		for deadline := time.Now().Add(5 * time.Second); asked.Load() < 2; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("not tried again")
			}
		}
		onMain(func() {
			for _, notAllowed := range *told {
				if notAllowed {
					t.Errorf("told %v for a missing microphone", *told)
				}
			}
		})
	})
}

// The tests' events run on the GTK main loop: the meter's handlers touch
// widgets.
func TestGTKEventsRunOnTheMainLoop(t *testing.T) {
	needGTK(t)
	b := bus.New(nil)
	t.Cleanup(b.Close)
	owner := make(chan bool, 1)
	t.Cleanup(bus.Subscribe(b, func(bus.InputLevel) { owner <- glib.MainContextDefault().IsOwner() }))
	b.Emit(bus.InputLevel{LevelDB: -30})
	select {
	case ok := <-owner:
		if !ok {
			t.Error("the event ran on another thread")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the event did not arrive")
	}
}

// The level display listens on a stream named for it in the system's
// volume controls.
func TestGTKMeterStreamIsNamed(t *testing.T) {
	needGTK(t)
	audio := &audiotest.Requests{}
	var win *gtk.Window
	onMain(func() {
		m := New(settings.NewMemory(), bus.New(nil), audio)
		win = gtk.NewWindow()
		win.SetChild(m.Root())
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	for deadline := time.Now().Add(5 * time.Second); len(audio.Seen()) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the meter never opened the microphone")
		}
	}
	if r := audio.Seen()[0]; !r.CaptureOnly || r.CaptureStream != "Microphone level" {
		t.Errorf("the meter opened %+v, want only the microphone, named %q", r, "Microphone level")
	}
}
