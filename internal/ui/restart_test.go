package ui

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/bustest"
	"github.com/one337/murmel/internal/ui/searchprovider"
)

// shownDestroyed is the warning GTK gives when a destroyed window is shown.
const shownDestroyed = "shown after it has been destroyed"

// uiWarnings collects the log messages (GTK's warnings come through slog)
// that contain one of its texts, and writes every message on through a
// text handler of its own (slog's default one would write back here).
type uiWarnings struct {
	next  slog.Handler
	texts []string
	mu    sync.Mutex
	seen  []string
}

func (w *uiWarnings) Enabled(context.Context, slog.Level) bool { return true }
func (w *uiWarnings) WithAttrs([]slog.Attr) slog.Handler       { return w }
func (w *uiWarnings) WithGroup(string) slog.Handler            { return w }
func (w *uiWarnings) Handle(ctx context.Context, r slog.Record) error {
	for _, text := range w.texts {
		if strings.Contains(r.Message, text) {
			w.mu.Lock()
			w.seen = append(w.seen, r.Message)
			w.mu.Unlock()
		}
	}
	return w.next.Handle(ctx, r)
}

// catchUIWarnings fails the test at its end if a log message containing
// one of texts came while it ran.
func catchUIWarnings(t *testing.T, texts ...string) {
	t.Helper()
	before := slog.Default()
	w := &uiWarnings{next: slog.NewTextHandler(os.Stderr, nil), texts: texts}
	slog.SetDefault(slog.New(w))
	t.Cleanup(func() {
		slog.SetDefault(before)
		w.mu.Lock()
		defer w.mu.Unlock()
		for _, m := range w.seen {
			t.Errorf("GTK warned: %s", m)
		}
	})
}

// quitLikeTheShell quits as the launcher's Quit does, agreeing to the
// question when connected, and returns the window that was open.
func quitLikeTheShell(t *testing.T, app *App, connected bool) *Window {
	t.Helper()
	var w *Window
	onMain(func() {
		w = app.window
		app.ActivateAction("quit", nil)
	})
	if connected {
		waitMain(t, "the question to quit", func() bool { return w.quitAsking })
		onMain(func() { app.ActivateAction(quitAnywayAction, nil) })
	}
	waitMain(t, "the window to close", func() bool { return !w.IsVisible() })
	return w
}

// A start that reaches Murmel after its window was closed, while it is
// still ending, shows no window: not the closed one, empty or with the
// last connection, and no new one.
func TestGTKStartAfterQuitShowsNoWindow(t *testing.T) {
	needGTK(t)
	for _, connected := range []bool{false, true} {
		name := "not connected"
		if connected {
			name = "connected"
		}
		t.Run(name, func(t *testing.T) {
			app, b := testApp(t)
			if connected {
				b.Emit(bus.Connected{})
				waitMain(t, "the window to see the connection", func() bool { return app.window.connected })
			}
			var requests, chats int
			onMain(func() {
				app.OnConnect(func(ConnectRequest) { requests++ })
				app.OnOpenChat(func(uint32) { chats++ })
			})
			catchUIWarnings(t, shownDestroyed)
			closed := quitLikeTheShell(t, app, connected)
			onMain(func() {
				app.Activate()
				app.ActivateAction("connect", nil)
				app.ActivateAction("open-chat", glib.NewVariantString("1"))
				app.Open([]gio.Filer{gio.NewFileForURI("mumble://voice.example.org/")}, "")
				commandLine(app, nil, "fullscreen")
			})
			// The requests are handled; a window would be shown by now.
			onMain(func() {})
			onMain(func() {
				if requests != 0 || chats != 0 {
					t.Errorf("after the window was closed: %d connect dialogs, %d conversations opened; want none", requests, chats)
				}
				if closed.IsVisible() {
					t.Error("the closed window is shown again")
				}
				if app.window != nil {
					t.Error("a new window was built after the window was closed")
				}
			})
		})
	}
}

// A search result chosen while the window stays behind waits a moment for
// the window to come forward; when the window is closed meanwhile, as on a
// quit, the result neither connects nor shows a window, and neither does a
// result chosen after the window was closed.
func TestGTKSearchResultAfterQuitShowsNoWindow(t *testing.T) {
	needGTK(t)
	addr := bustest.Start(t, "")
	st := settings.NewMemory()
	st.SetServers([]settings.ServerEntry{{Label: "Game Night", Host: "voice.example.org", Port: 64738, Username: "anna"}})
	dial := func() *gio.DBusConnection {
		conn, err := gio.NewDBusConnectionForAddressSync(context.Background(), addr,
			gio.DBusConnectionFlagsAuthenticationClient|gio.DBusConnectionFlagsMessageBusConnection, nil)
		if err != nil {
			t.Fatal(err)
		}
		// Held to the end: the search is exported on it, and nothing
		// else keeps it.
		t.Cleanup(func() { _ = conn.CloseSync(context.Background()) })
		return conn
	}
	b := bus.New(nil)
	t.Cleanup(b.Close)
	var app *App
	var dest string
	connects, switches := 0, 0
	onMain(func() {
		app = NewApp(st, b, audiotest.Opener{})
		app.SetFlags(app.Flags() | gio.ApplicationNonUnique)
		app.OnWindowCreated(func(*Window) {
			app.OnSearch(SearchHandlers{
				Shown:      func() (searchprovider.Shown, bool) { return searchprovider.Shown{}, false },
				Connect:    func(settings.ServerEntry, bool) bool { connects++; return true },
				ShowSwitch: func() { switches++ },
			})
		})
		owner := dial()
		if err := app.ExportSearchProvider(owner); err != nil {
			t.Errorf("export: %v", err)
		}
		dest = owner.UniqueName()
		if err := app.Register(context.Background()); err != nil {
			t.Errorf("register: %v", err)
		}
		app.ensureWindow()
		// No notification service: a result for a window behind would
		// bring the window forward.
		app.searchNotice = searchNotice{
			ready:    func() bool { return false },
			send:     func(string, SearchNotice) {},
			withdraw: func(string) {},
		}
	})
	t.Cleanup(func() {
		onMain(func() {
			if app.window != nil {
				app.window.Destroy()
			}
			app.cancel()
		})
	})
	catchUIWarnings(t, shownDestroyed)
	activateOther(t, app)

	client := dial()
	choose := func() {
		t.Helper()
		reply, err := client.CallSync(context.Background(), dest, searchprovider.ObjectPath, "org.gnome.Shell.SearchProvider2", "GetInitialResultSet",
			glib.NewVariantTuple([]*glib.Variant{glib.NewVariantStrv([]string{"game"})}), nil, gio.DBusCallFlagsNoAutoStart, 5000)
		if err != nil {
			t.Fatal(err)
		}
		ids := reply.ChildValue(0).Strv()
		if len(ids) != 1 {
			t.Fatalf("results %q, want the saved connection", ids)
		}
		if _, err := client.CallSync(context.Background(), dest, searchprovider.ObjectPath, "org.gnome.Shell.SearchProvider2", "ActivateResult",
			glib.NewVariantTuple([]*glib.Variant{glib.NewVariantString(ids[0]), glib.NewVariantStrv([]string{"game"}), glib.NewVariantUint32(0)}),
			nil, gio.DBusCallFlagsNoAutoStart, 5000); err != nil {
			t.Fatal(err)
		}
	}

	choose()
	closed := quitLikeTheShell(t, app, false)
	// Past the wait for the window to come forward.
	time.Sleep(time.Duration(searchFrontWait)*time.Millisecond + 200*time.Millisecond)
	choose()
	onMain(func() { app.ActivateAction(showSwitchAction, nil) })
	onMain(func() {})
	onMain(func() {
		if connects != 0 || switches != 0 {
			t.Errorf("after the window was closed: %d connections, %d switch questions; want none", connects, switches)
		}
		if closed.IsVisible() {
			t.Error("the closed window is shown again")
		}
		if app.window != nil {
			t.Error("a new window was built after the window was closed")
		}
	})
}

// Closing the window ends Murmel at once, also when it serves the GNOME
// Shell search (whose start without a window waits for further calls),
// and a start right after the quit does not reach the ending Murmel. The
// test runs again in a process of its own with a session bus of its own,
// where Murmel runs as it does on the desktop.
func TestGTKClosingTheWindowEndsMurmel(t *testing.T) {
	needGTK(t)
	mode := os.Getenv("MURMEL_TEST_CLOSE")
	if mode == "" {
		for _, mode := range []string{"not connected", "connected"} {
			t.Run(mode, func(t *testing.T) {
				addr := bustest.Start(t, "")
				cmd := exec.Command(os.Args[0], "-test.run=^TestGTKClosingTheWindowEndsMurmel$", "-test.v", "-test.count=1") //nolint:gosec // runs this test program itself again
				cmd.Env = append(os.Environ(), "MURMEL_TEST_CLOSE="+mode, "DBUS_SESSION_BUS_ADDRESS="+addr)
				out, err := cmd.CombinedOutput()
				if err != nil || !strings.Contains(string(out), "--- PASS: TestGTKClosingTheWindowEndsMurmel") {
					t.Fatalf("the test with its own session bus failed (%v):\n%s", err, out)
				}
				if strings.Contains(string(out), shownDestroyed) {
					t.Errorf("a closed window was shown again:\n%s", out)
				}
			})
		}
		return
	}

	connected := mode == "connected"
	b := bus.New(nil)
	t.Cleanup(b.Close)
	var app *App
	onMain(func() {
		app = NewApp(settings.NewMemory(), b, audiotest.Opener{})
		conn, err := gio.BusGetSync(context.Background(), gio.BusTypeSession)
		if err != nil {
			t.Errorf("session bus: %v", err)
			return
		}
		if err := app.ExportSearchProvider(conn); err != nil {
			t.Errorf("export: %v", err)
		}
	})
	if app.InactivityTimeout() != searchInactivity {
		t.Fatalf("inactivity timeout %d ms, want %d: the test would not show that closing ends Murmel",
			app.InactivityTimeout(), searchInactivity)
	}
	ended := make(chan int, 1)
	go onMain(func() { ended <- app.Run([]string{"murmel"}) })
	waitMain(t, "the window", func() bool { return app.window != nil && app.window.IsVisible() })
	if connected {
		b.Emit(bus.Connected{})
		waitMain(t, "the window to see the connection", func() bool { return app.window.connected })
	}

	starter, err := gio.NewDBusConnectionForAddressSync(context.Background(), os.Getenv("DBUS_SESSION_BUS_ADDRESS"),
		gio.DBusConnectionFlagsAuthenticationClient|gio.DBusConnectionFlagsMessageBusConnection, nil)
	if err != nil {
		t.Fatal(err)
	}
	quitLikeTheShell(t, app, connected)
	quit := time.Now()
	// The launcher starts Murmel again right away; the call finds the
	// ending Murmel or none (it is not answered then).
	go func() {
		_, _ = starter.CallSync(context.Background(), settings.SchemaID, "/io/github/one337/murmel", "org.freedesktop.Application",
			"Activate", glib.NewVariantTuple([]*glib.Variant{glib.NewVariantDict(nil).End()}), nil, gio.DBusCallFlagsNoAutoStart, 2000)
	}()
	select {
	case <-ended:
		if d := time.Since(quit); d > 2*time.Second {
			t.Errorf("Murmel ended %v after its window closed, want at once", d.Round(time.Millisecond))
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Murmel still runs 15 s after its window closed")
	}
}
