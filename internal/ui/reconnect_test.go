package ui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
)

// startPageView is what the start page shows and offers.
type startPageView struct {
	title, desc, main  string
	cancel             bool // Cancel shown
	tryNow, disconnect bool // the actions enabled
}

func viewStartPage(app *App) (v startPageView) {
	onMain(func() {
		s := app.window.empty
		v = startPageView{
			title: s.page.Title(), desc: s.page.Description(), main: s.main.Label(),
			cancel:     s.cancel.IsVisible(),
			tryNow:     app.ActionEnabled("reconnect-now"),
			disconnect: app.ActionEnabled("disconnect"),
		}
	})
	return v
}

func waitView(t *testing.T, app *App, what string, want startPageView) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		got := viewStartPage(app)
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: start page %+v, want %+v", what, got, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// While a reconnect runs, the start page says so and offers Try Now and
// Cancel, and Disconnect is available; once it ends, the page is back to
// Server Manager….
func TestGTKStartPageDuringReconnect(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	notConnected := startPageView{
		title: i18n.Tr("Not connected"), desc: i18n.Tr("Join a Mumble server to start talking."),
		main: i18n.Tr("Server Manager…"),
	}
	waitView(t, app, "at the start", notConnected)

	b.Emit(bus.Connected{SelfSession: 5})
	waitMain(t, "the window to see the connection", func() bool { return app.window.connected })
	b.Emit(bus.Disconnected{Reason: bus.DisconnectError})
	b.Emit(bus.Reconnecting{Server: "voice.example:64738", Next: time.Now().Add(30 * time.Second)})
	waiting := startPageView{
		title: i18n.Tr("Connection Lost"), main: i18n.Tr("Try Now"),
		cancel: true, tryNow: true, disconnect: true,
	}
	waitMain(t, "the wait", func() bool { return app.window.empty.page.Title() == i18n.Tr("Connection Lost") })
	got := viewStartPage(app)
	waiting.desc = got.desc // 30 or 29 seconds, depending on the moment
	if want30, want29 := "Trying again in 30 seconds.", "Trying again in 29 seconds."; got.desc != want30 && got.desc != want29 {
		t.Errorf("waiting: description %q", got.desc)
	}
	waitView(t, app, "waiting", waiting)

	b.Emit(bus.ConnectionStarting{Reconnect: true})
	attempting := waiting
	attempting.desc = "Reconnecting to voice.example:64738…"
	waitView(t, app, "attempting", attempting)

	b.Emit(bus.Reconnecting{Server: "voice.example:64738", Next: time.Now().Add(time.Second)})
	waitMain(t, "the next wait", func() bool { return app.window.empty.page.Description() == "Trying again in 1 second." })

	b.Emit(bus.ReconnectEnded{})
	waitView(t, app, "after the end", notConnected)
	if tip := statusTooltip(app); tip != i18n.Tr("Not connected") {
		t.Errorf("status tooltip %q after the end", tip)
	}
}

func statusTooltip(app *App) (tip string) {
	onMain(func() { tip = app.window.status.dotHolder.TooltipText() })
	return tip
}

// The status dot says that Murmel reconnects.
func TestGTKStatusShowsReconnect(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	b.Emit(bus.Connected{SelfSession: 5})
	b.Emit(bus.Disconnected{Reason: bus.DisconnectError})
	b.Emit(bus.Reconnecting{Server: "voice.example:64738", Next: time.Now().Add(5 * time.Second)})
	waitMain(t, "the tooltip", func() bool {
		return app.window.status.dotHolder.TooltipText() == i18n.Tr("Reconnecting…")
	})
	b.Emit(bus.Connected{SelfSession: 5})
	waitView(t, app, "connected again", startPageView{
		title: i18n.Tr("Not connected"), desc: i18n.Tr("Join a Mumble server to start talking."),
		main: i18n.Tr("Server Manager…"), disconnect: true,
	})
}

// The server's address is plain text on the page.
func TestGTKStartPageShowsTheServerAsText(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	b.Emit(bus.Reconnecting{Server: "<b>a&b</b>:1", Next: time.Now()})
	waitMain(t, "the attempt", func() bool {
		return app.window.empty.page.Description() == glib.MarkupEscapeText("Reconnecting to <b>a&b</b>:1…")
	})
}

// The buttons work from the keyboard: Try Now and Cancel take the focus
// and send their requests, and the focus does not jump while the page
// changes.
func TestGTKStartPageKeyboard(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	var nowReqs, cancelReqs int
	stop1 := bus.Subscribe(b, func(bus.ReconnectNowRequested) { nowReqs++ })
	stop2 := bus.Subscribe(b, func(bus.DisconnectRequested) { cancelReqs++ })
	t.Cleanup(func() { stop1(); stop2() })
	onMain(func() { app.window.Present() })
	s := app.window.empty
	focused := func(w gtk.Widgetter) func() bool {
		return func() bool {
			f := app.window.Focus()
			return f != nil && sameWidget(f, w)
		}
	}
	onMain(func() { s.main.GrabFocus() })
	waitMain(t, "Server Manager… to take the focus", focused(s.main))

	b.Emit(bus.Reconnecting{Server: "voice.example:64738", Next: time.Now().Add(30 * time.Second)})
	waitMain(t, "Try Now", func() bool { return s.main.Label() == i18n.Tr("Try Now") })
	waitMain(t, "the focus to stay on the button", focused(s.main))
	onMain(func() {
		if !s.main.FocusOnClick() || !s.cancel.CanFocus() || !s.main.CanFocus() {
			t.Error("a button cannot take the focus")
		}
		s.main.Activate() // Enter or Space on the focused button
	})
	waitMain(t, "Try Now to ask for an attempt", func() bool { return nowReqs == 1 })
	b.Emit(bus.ConnectionStarting{Reconnect: true})
	waitMain(t, "the attempt", func() bool { return s.page.Description() == "Reconnecting to voice.example:64738…" })
	waitMain(t, "the focus to stay on the button", focused(s.main))

	onMain(func() { s.cancel.GrabFocus() })
	waitMain(t, "Cancel to take the focus", focused(s.cancel))
	onMain(func() { s.cancel.Activate() })
	waitMain(t, "Cancel to end the reconnect", func() bool { return cancelReqs == 1 })
	b.Emit(bus.ReconnectEnded{})
	waitMain(t, "Server Manager…", func() bool { return s.main.Label() == i18n.Tr("Server Manager…") && !s.cancel.IsVisible() })
	waitMain(t, "the focus to move from the hidden Cancel to Server Manager…", focused(s.main))
}
