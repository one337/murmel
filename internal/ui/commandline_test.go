package ui

import (
	"context"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
)

// startApp builds the application as a start from the command line finds
// it: registered, no window yet. It records the connect requests.
func startApp(t *testing.T) (*App, func() []ConnectRequest) {
	t.Helper()
	b := bus.New(nil)
	var app *App
	var reqs []ConnectRequest
	onMain(func() {
		app = NewApp(settings.NewMemory(), b, audiotest.Opener{})
		app.SetFlags(app.Flags() | gio.ApplicationNonUnique)
		if err := app.Register(context.Background()); err != nil {
			t.Errorf("register: %v", err)
			return
		}
		app.OnConnect(func(req ConnectRequest) { reqs = append(reqs, req) })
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
	return app, func() []ConnectRequest {
		var out []ConnectRequest
		onMain(func() { out = append(out, reqs...) })
		return out
	}
}

// options is the option dictionary of a start with the given options set.
func options(set ...string) *glib.VariantDict {
	d := glib.NewVariantDict(nil)
	for _, name := range set {
		d.InsertValue(name, glib.NewVariantBoolean(true))
	}
	return d
}

func commandLine(app *App, args []string, set ...string) {
	app.commandLine(args, options(set...), gio.NewFileForCommandlineArg)
}

func hosts(reqs []ConnectRequest) []string {
	out := make([]string, len(reqs))
	for i, r := range reqs {
		out[i] = r.Host
	}
	return out
}

// --fullscreen opens the window in fullscreen.
func TestGTKCommandLineFullscreenOpensFullscreen(t *testing.T) {
	needGTK(t)
	app, requests := startApp(t)
	onMain(func() { commandLine(app, nil, "fullscreen") })
	waitMain(t, "a fullscreen window", func() bool {
		return app.window != nil && app.window.IsVisible() && app.window.IsFullscreen()
	})
	if r := requests(); len(r) != 0 {
		t.Errorf("connect requests without a link: %v", hosts(r))
	}
}

// Without options the window opens as before, not in fullscreen.
func TestGTKCommandLineWithoutOptionsOpensWindow(t *testing.T) {
	needGTK(t)
	app, requests := startApp(t)
	onMain(func() { commandLine(app, nil) })
	waitMain(t, "the window", func() bool { return app.window != nil && app.window.IsVisible() })
	onMain(func() {
		if app.window.IsFullscreen() {
			t.Error("the window is in fullscreen without --fullscreen")
		}
	})
	if r := requests(); len(r) != 0 {
		t.Errorf("connect requests without a link: %v", hosts(r))
	}
}

// Links on the command line open the connect dialog for each, in order,
// with and without --fullscreen.
func TestGTKCommandLineLinksRequestConnect(t *testing.T) {
	needGTK(t)
	for _, fullscreen := range []bool{false, true} {
		app, requests := startApp(t)
		var set []string
		if fullscreen {
			set = []string{"fullscreen"}
		}
		onMain(func() {
			commandLine(app, []string{"mumble://alice@one.invalid:64739/Lobby", "mumble://bob@two.invalid/"}, set...)
		})
		waitMain(t, "the window", func() bool { return app.window != nil && app.window.IsVisible() })
		if fullscreen {
			waitMain(t, "fullscreen", func() bool { return app.window.IsFullscreen() })
		} else {
			onMain(func() {
				if app.window.IsFullscreen() {
					t.Error("the window is in fullscreen without --fullscreen")
				}
			})
		}
		r := requests()
		if got := hosts(r); len(got) != 2 || got[0] != "one.invalid" || got[1] != "two.invalid" {
			t.Fatalf("fullscreen=%v: connect requests for %v, want [one.invalid two.invalid]", fullscreen, got)
		}
		if r[0].Username != "alice" || r[0].Port != 64739 || len(r[0].ChannelPath) != 1 || r[0].ChannelPath[0] != "Lobby" {
			t.Errorf("fullscreen=%v: first request %+v", fullscreen, r[0])
		}
	}
}

// run starts the application in this process as `murmel args...` would:
// the real option parsing and command-line handler. A second call while the
// first runs is a start with Murmel already running. Each Run ends when the
// window is closed, which the test's cleanup does.
func run(t *testing.T, app *App, args ...string) {
	t.Helper()
	done := make(chan int, 1)
	glib.IdleAdd(func() bool {
		done <- app.Run(append([]string{"murmel"}, args...))
		return false
	})
	t.Cleanup(func() {
		onMain(func() {
			if app.window != nil {
				app.window.Destroy()
			}
		})
		select {
		case code := <-done:
			if code != 0 {
				t.Errorf("murmel %v: exit status %d", args, code)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("murmel %v: still running after its window closed", args)
		}
	})
}

// settled waits until the window is shown and a few main loop rounds have
// passed, so a fullscreen request would have arrived.
func settled(t *testing.T, app *App) {
	t.Helper()
	waitMain(t, "the window", func() bool { return app.window != nil && app.window.IsVisible() })
	for range 5 {
		onMain(func() {})
	}
	time.Sleep(100 * time.Millisecond)
}

// Started without options, the window is not in fullscreen.
func TestGTKStartWithoutOptionIsNotFullscreen(t *testing.T) {
	needGTK(t)
	app, _ := startApp(t)
	run(t, app)
	settled(t, app)
	onMain(func() {
		if app.window.IsFullscreen() {
			t.Error("the window is in fullscreen without --fullscreen")
		}
	})
}

// Started with --fullscreen, the window opens in fullscreen; a link next
// to it still opens the connect dialog.
func TestGTKStartWithFullscreenOption(t *testing.T) {
	needGTK(t)
	app, requests := startApp(t)
	run(t, app, "--fullscreen", "mumble://alice@one.invalid/")
	waitMain(t, "a fullscreen window", func() bool {
		return app.window != nil && app.window.IsVisible() && app.window.IsFullscreen()
	})
	if got := hosts(requests()); len(got) != 1 || got[0] != "one.invalid" {
		t.Errorf("connect requests for %v, want [one.invalid]", got)
	}
}

// A second start reaches the running window: without --fullscreen it stays
// out of fullscreen, with it it goes into fullscreen. The window is hidden
// first: without a window manager only a window that is not shown takes
// the fullscreen state at once, so a stray request would show.
func TestGTKSecondStartFullscreenOnlyWhenAsked(t *testing.T) {
	needGTK(t)
	app, _ := startApp(t)
	run(t, app)
	settled(t, app)
	var first *Window
	onMain(func() {
		first = app.window
		app.window.SetVisible(false)
		commandLine(app, nil)
	})
	settled(t, app)
	onMain(func() {
		if app.window != first {
			t.Error("a second start created another window")
		}
		if app.window.IsFullscreen() {
			t.Error("a second start without --fullscreen put the window into fullscreen")
		}
		app.window.SetVisible(false)
		commandLine(app, nil, "fullscreen")
	})
	waitMain(t, "fullscreen after a second start with --fullscreen", func() bool {
		return app.window.IsVisible() && app.window.IsFullscreen()
	})
}

// startWiredApp is startApp with the connect handler installed when the
// window is created, as cmd/murmel does: before that, no handler exists.
func startWiredApp(t *testing.T) (*App, func() []ConnectRequest) {
	t.Helper()
	app, requests := startApp(t)
	onMain(func() {
		handler := app.connectRequested
		app.connectRequested = nil
		app.OnWindowCreated(func(*Window) { app.OnConnect(handler) })
	})
	return app, requests
}

// The Connect action opens the connect dialog also as the first thing a
// start does, from the launcher: the window opens with it.
func TestGTKConnectActionOpensTheWindowFirst(t *testing.T) {
	needGTK(t)
	app, requests := startWiredApp(t)
	onMain(func() { app.ActivateAction("connect", nil) })
	waitMain(t, "the window", func() bool { return app.window != nil && app.window.IsVisible() })
	if r := requests(); len(r) != 1 || r[0].Host != "" {
		t.Fatalf("connect requests %+v, want one without a server", r)
	}
	var first *Window
	onMain(func() {
		first = app.window
		app.ActivateAction("connect", nil)
	})
	if r := requests(); len(r) != 2 {
		t.Fatalf("%d connect requests after the second activation, want 2", len(r))
	}
	onMain(func() {
		if app.window != first {
			t.Error("the second activation created another window")
		}
	})
}

// --server-manager opens the window and the Server Manager, on the first
// start and on a second one; a link next to it opens only its own dialog.
func TestGTKCommandLineServerManagerOpensTheDialog(t *testing.T) {
	needGTK(t)
	app, requests := startWiredApp(t)
	onMain(func() { commandLine(app, nil, "server-manager") })
	waitMain(t, "the window", func() bool { return app.window != nil && app.window.IsVisible() })
	if r := requests(); len(r) != 1 || r[0].Host != "" {
		t.Fatalf("connect requests %+v, want one without a server", r)
	}
	onMain(func() { commandLine(app, nil, "server-manager") })
	if r := requests(); len(r) != 2 || r[1].Host != "" {
		t.Fatalf("connect requests %+v after a second start, want two without a server", r)
	}
	onMain(func() { commandLine(app, []string{"mumble://alice@one.invalid/"}, "server-manager") })
	if got := hosts(requests()); len(got) != 3 || got[2] != "one.invalid" {
		t.Fatalf("connect requests for %v, want the link's server last and no other", got)
	}
}

// Started as `murmel --server-manager` (the real option parsing), the
// Server Manager opens.
func TestGTKStartWithServerManagerOption(t *testing.T) {
	needGTK(t)
	app, requests := startWiredApp(t)
	run(t, app, "--server-manager")
	waitMain(t, "the window", func() bool { return app.window != nil && app.window.IsVisible() })
	if r := requests(); len(r) != 1 || r[0].Host != "" {
		t.Fatalf("connect requests %+v, want one without a server", r)
	}
}

// desktopActionOptions is the command line option each action of the
// desktop file starts the program with (launchers without D-Bus
// activation); the action keeps the id of the application action.
var desktopActionOptions = map[string]string{"connect": "server-manager"}

// Every action of the desktop file is an action of the application (the
// launcher activates it by its id over D-Bus) and starts the program with
// its option (launchers without D-Bus activation).
func TestGTKDesktopActionsAreApplicationActions(t *testing.T) {
	needGTK(t)
	app, _ := startApp(t)
	kf := glib.NewKeyFile()
	if err := kf.LoadFromFile("../../data/io.github.one337.murmel.desktop.in", glib.KeyFileNone); err != nil {
		t.Fatal(err)
	}
	ids, err := kf.StringList("Desktop Entry", "Actions")
	if err != nil || len(ids) == 0 {
		t.Fatalf("Actions: %v %v", ids, err)
	}
	for _, id := range ids {
		exec, err := kf.String("Desktop Action "+id, "Exec")
		if err != nil {
			t.Fatalf("action %s: %v", id, err)
		}
		option, ok := desktopActionOptions[id]
		if !ok {
			t.Errorf("action %s: no option known for it", id)
		}
		if want := "murmel --" + option; exec != want {
			t.Errorf("action %s: Exec=%s, want %s", id, exec, want)
		}
		onMain(func() {
			if app.LookupAction(id) == nil {
				t.Errorf("action %s is no action of the application", id)
			}
		})
	}
}
