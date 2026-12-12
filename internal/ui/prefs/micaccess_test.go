package prefs

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/audio/device"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
)

// micSystem is a sound system whose microphone fails with err until it is
// allowed.
type micSystem struct {
	audiotest.Opener
	err     error
	allowed *atomic.Bool
	asked   *atomic.Int32
}

func (s micSystem) Open(r device.Request) (device.Stream, error) {
	s.asked.Add(1)
	if s.allowed.Load() {
		return s.Opener.Open(r)
	}
	return nil, s.err
}

// shownRow is the mapped action row titled title inside w.
func shownRow(w gtk.Widgetter, title string) *adw.ActionRow {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if r, ok := coreglib.BaseObject(c).Cast().(*adw.ActionRow); ok && r.Title() == title && r.Mapped() {
			return r
		}
		if r := shownRow(c, title); r != nil {
			return r
		}
	}
	return nil
}

func buttonLabelled(w gtk.Widgetter, label string) *gtk.Button {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if b, ok := coreglib.BaseObject(c).Cast().(*gtk.Button); ok && b.Label() == label {
			return b
		}
		if b := buttonLabelled(c, label); b != nil {
			return b
		}
	}
	return nil
}

// Below the level meter, a row says that the microphone is not allowed;
// its button asks for the instructions. Once allowed, the row goes away. A
// missing or working microphone has no such row.
func TestGTKMicNotAllowedRowBelowTheMeter(t *testing.T) {
	needGTK(t)
	notAllowed := fmt.Errorf("%w (%w)", device.ErrCaptureNotAllowed, device.ErrCapture)
	for _, tt := range []struct {
		name    string
		err     error
		allowed bool
		row     bool
	}{
		{"not allowed", notAllowed, false, true},
		{"missing", fmt.Errorf("%w: open: no such source", device.ErrCapture), false, false},
		{"allowed", nil, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mgr, err := certs.NewManager(certs.WithDataDir(t.TempDir()))
			if err != nil {
				t.Fatal(err)
			}
			b := bus.New(nil)
			t.Cleanup(b.Close)
			var help, asked atomic.Int32
			var allowed atomic.Bool
			allowed.Store(tt.allowed)
			t.Cleanup(bus.Subscribe(b, func(bus.AudioPermissionHelpRequested) { help.Add(1) }))
			win := testWindow(t)
			var pw *Window
			onMain(func() {
				pw = New(settings.NewMemory(), mgr, fixedPasswords{}, nil, micSystem{err: tt.err, allowed: &allowed, asked: &asked}, b, nil)
				pw.SetVisiblePageName(ui.PrefsInputPage)
				pw.Present(win)
			})
			t.Cleanup(func() { onMain(func() { pw.ForceClose() }) })
			const title = "Microphone Not Allowed"
			// Not shown before the microphone was asked for.
			until(t, "the meter", func() bool {
				area := findType(pw, "GtkDrawingArea")
				if area == nil || !gtk.BaseWidget(area).Mapped() {
					return false
				}
				if asked.Load() == 0 && shownRow(pw, title) != nil {
					t.Error("the row shows before the microphone was asked for")
				}
				return true
			})
			if !tt.row {
				until(t, "the microphone asked for", func() bool { return asked.Load() > 0 })
				time.Sleep(200 * time.Millisecond)
				onMain(func() {
					if shownRow(pw, title) != nil {
						t.Error("the row shows")
					}
				})
				return
			}
			var row *adw.ActionRow
			until(t, "the row", func() bool { row = shownRow(pw, title); return row != nil })
			onMain(func() {
				// In the same list as the meter, right below it.
				if above := row.PrevSibling(); above == nil || findType(above, "GtkDrawingArea") == nil {
					t.Error("the row is not right below the meter")
				}
				buttonLabelled(row, "Instructions").Activate()
			})
			until(t, "the request for the instructions", func() bool { return help.Load() == 1 })
			allowed.Store(true)
			b.Emit(bus.AudioPermissionGranted{})
			until(t, "the row gone", func() bool { return shownRow(pw, title) == nil })
		})
	}
}
