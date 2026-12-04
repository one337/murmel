package ui

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/gsignaltest"
)

// micLevels counts the InputLevel events the idle microphone reports.
func micLevels(t *testing.T, b *bus.Bus) *atomic.Int64 {
	t.Helper()
	var n atomic.Int64
	unsub := bus.Subscribe(b, func(bus.InputLevel) { n.Add(1) })
	t.Cleanup(unsub)
	return &n
}

// waitMicSilent fails unless the microphone stops reporting levels: no
// event within half a second, after a moment for those already queued.
func waitMicSilent(t *testing.T, levels *atomic.Int64) {
	t.Helper()
	time.Sleep(200 * time.Millisecond)
	before := levels.Load()
	time.Sleep(500 * time.Millisecond)
	if after := levels.Load(); after != before {
		t.Fatalf("the microphone still reports levels after the window is gone (%d more)", after-before)
	}
}

// removeWindow runs remove on app's window on the main loop and fails
// unless the window context has ended by the time remove returns.
func removeWindow(t *testing.T, app *App, remove func(*Window)) *Window {
	t.Helper()
	var w *Window
	var live bool
	onMain(func() {
		w = app.window
		remove(w)
		app.window = nil
		live = w.ctx.Err() == nil
	})
	if live {
		t.Fatal("the window context is still live after the window is gone")
	}
	return w
}

// checkWindowReleased fails unless the gone window w closed the microphone and left no handler on app (which would keep
// the window's closure).
func checkWindowReleased(t *testing.T, app *App, w *Window, levels *atomic.Int64) {
	t.Helper()
	var connected bool
	onMain(func() { connected = gsignaltest.Connected(app, w.removed) })
	if connected {
		t.Error("the application still holds the window-removed handler of the gone window")
	}
	waitMain(t, "the idle microphone to close", func() bool {
		return !w.status.idle.running && w.status.idle.mon == nil
	})
	waitMicSilent(t, levels)
}

// holdsHandler fails unless app holds the window-removed handler of its
// window (so checkWindowReleased can tell it went).
func holdsHandler(t *testing.T, app *App) {
	t.Helper()
	var connected bool
	onMain(func() { connected = gsignaltest.Connected(app, app.window.removed) })
	if !connected {
		t.Fatal("the application holds no window-removed handler for its window")
	}
}

func TestGTKDestroyedWindowReleasesMicrophone(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	levels := micLevels(t, b)
	waitMain(t, "the idle microphone to report levels", func() bool { return levels.Load() > 0 })
	holdsHandler(t, app)

	w := removeWindow(t, app, (*Window).Destroy)
	checkWindowReleased(t, app, w, levels)
}

func TestGTKClosedWindowReleasesMicrophone(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	levels := micLevels(t, b)
	waitMain(t, "the idle microphone to report levels", func() bool { return levels.Load() > 0 })
	holdsHandler(t, app)

	// Not connected: no confirmation, close-request lets the window go.
	w := removeWindow(t, app, (*Window).Close)
	checkWindowReleased(t, app, w, levels)
}

func TestGTKUnshownWindowReleasesMicrophone(t *testing.T) {
	needGTK(t)
	b := bus.New(nil)
	t.Cleanup(b.Close)
	levels := micLevels(t, b)
	var app *App
	onMain(func() {
		app = NewApp(settings.NewMemory(), b, audiotest.Opener{})
		app.SetFlags(app.Flags() | gio.ApplicationNonUnique)
		if err := app.Register(context.Background()); err != nil {
			t.Errorf("register: %v", err)
			return
		}
		app.createWindow() // built, never presented
	})
	t.Cleanup(func() { onMain(app.cancel) })
	waitMain(t, "the idle microphone to report levels", func() bool { return levels.Load() > 0 })
	holdsHandler(t, app)

	var shown bool
	onMain(func() { shown = app.window.Mapped() || app.window.Realized() })
	if shown {
		t.Fatal("the window was shown")
	}
	w := removeWindow(t, app, (*Window).Destroy)
	checkWindowReleased(t, app, w, levels)
}
