package ui

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/testguard"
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
	os.Exit(audiotest.Done(runTests(m)))
}

func runTests(m *testing.M) int {
	if os.Getenv("MURMEL_GTK_TESTS") == "" || !gtk.InitCheck() {
		return m.Run()
	}
	adw.Init()
	gtkReady = true
	loop := glib.NewMainLoop(nil, false)
	code := 0
	go func() {
		code = m.Run()
		glib.IdleAdd(func() bool { loop.Quit(); return false })
	}()
	loop.Run()
	return code
}

// needGTK skips a test without GTK and a display, except in CI, where a
// GTK test that cannot run is a failure.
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

// waitMain polls cond on the main loop until it holds or two seconds pass.
func waitMain(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		var ok bool
		onMain(func() { ok = cond() })
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// testApp builds the application with its main window and the synthetic
// microphone. The application is registered without D-Bus (non-unique),
// as GTK only takes windows of a registered application.
func testApp(t *testing.T) (*App, *bus.Bus) {
	t.Helper()
	return testAppWith(t, settings.NewMemory())
}

// testAppWith is testApp with the given settings.
func testAppWith(t *testing.T, st settings.Settings) (*App, *bus.Bus) {
	t.Helper()
	return testAppOn(t, st, bus.New(nil))
}

// testAppOn is testAppWith on the given bus (subscribed before the
// window exists).
func testAppOn(t *testing.T, st settings.Settings, b *bus.Bus) (*App, *bus.Bus) {
	t.Helper()
	var app *App
	onMain(func() {
		app = NewApp(st, b, audiotest.Opener{})
		app.SetFlags(app.Flags() | gio.ApplicationNonUnique)
		if err := app.Register(context.Background()); err != nil {
			t.Errorf("register: %v", err)
			return
		}
		app.ensureWindow()
	})
	t.Cleanup(func() {
		onMain(func() {
			if app.window != nil {
				app.window.Destroy()
			}
			app.cancel()
		})
		b.Close()
	})
	return app, b
}
