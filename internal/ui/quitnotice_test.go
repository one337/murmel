package ui

import (
	"strings"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
)

// noticeLog records the quit notices sent and withdrawn, in order; only
// touched on the main thread.
type noticeLog struct{ events []string }

func (l *noticeLog) replace(app *App) {
	app.quitNotice = quitNotice{
		send: func(id, title, body string) {
			l.events = append(l.events, "send "+id+": "+title+" | "+body)
		},
		withdraw: func(id string) { l.events = append(l.events, "withdraw "+id) },
	}
}

func (l *noticeLog) count(prefix string) int {
	n := 0
	for _, e := range l.events {
		if strings.HasPrefix(e, prefix) {
			n++
		}
	}
	return n
}

// quitNoticeApp is a test app connected to example.test whose quit
// notices go to the returned log, with the event notifications all off.
func quitNoticeApp(t *testing.T) (*App, *bus.Bus, *noticeLog) {
	t.Helper()
	st := settings.NewMemory()
	st.SetNotifyPrivateMessages(false)
	st.SetNotifyReconnect(false)
	st.SetNotifyChannelPresence(false)
	st.SetNotifyServerPresence(false)
	app, b := testAppWith(t, st)
	log := &noticeLog{}
	onMain(func() { log.replace(app) })
	b.Emit(bus.Connected{})
	b.Emit(bus.ConnectionInfo{Address: "example.test:64738"})
	waitMain(t, "the window to see the connection", func() bool {
		return app.window.connected && app.window.serverTitle.Title() == "example.test"
	})
	return app, b, log
}

// activateOther presents a second window and waits until it, not the main
// window, is active.
func activateOther(t *testing.T, app *App) *gtk.Window {
	t.Helper()
	var other *gtk.Window
	onMain(func() {
		other = gtk.NewWindow()
		other.SetDefaultSize(200, 100)
		other.Present()
	})
	t.Cleanup(func() { onMain(func() { other.Destroy() }) })
	waitMain(t, "the other window to become active", func() bool {
		return other.IsActive() && !app.window.IsActive()
	})
	return other
}

// noticeShowing quits while another window is active and, once the main
// window came forward, makes the other one active again and quits once
// more: the question is open, the notice showing and the window inactive.
func noticeShowing(t *testing.T) (*App, *bus.Bus, *noticeLog) {
	t.Helper()
	app, b, log := quitNoticeApp(t)
	other := activateOther(t, app)
	onMain(func() { app.ActivateAction("quit", nil) })
	waitMain(t, "the window to come forward", func() bool { return app.window.IsActive() })
	onMain(func() { other.Present() })
	waitMain(t, "the other window to become active again", func() bool { return !app.window.IsActive() })
	onMain(func() { app.ActivateAction("quit", nil) })
	onMain(func() {
		if n := log.count("send "); n != 2 {
			t.Fatalf("notices sent = %d, want 2: %q", n, log.events)
		}
		if last := log.events[len(log.events)-1]; !strings.HasPrefix(last, "send ") {
			t.Fatalf("the notice of the second quit is not showing: %q", log.events)
		}
		if n := openDialogs(app); n != 1 {
			t.Fatalf("open dialogs = %d, want 1 (the question)", n)
		}
	})
	return app, b, log
}

// Quitting while connected and another window is active sends the notice,
// even with every event notification off; the window coming forward takes
// it back.
func TestGTKQuitWhileInactiveSendsNotice(t *testing.T) {
	needGTK(t)
	app, _, log := quitNoticeApp(t)
	activateOther(t, app)
	onMain(func() { app.ActivateAction("quit", nil) })
	onMain(func() {
		want := "send quit: Murmel is still connected | Quitting ends the connection to “example.test”."
		if len(log.events) == 0 || log.events[0] != want {
			t.Errorf("notices = %q, want first %q", log.events, want)
		}
	})
	waitMain(t, "the window to come forward", func() bool { return app.window.IsActive() })
	waitMain(t, "the notice to be withdrawn", func() bool { return log.count("withdraw quit") == 1 })
}

// Quitting from the active window, or without a connection, sends no
// notice.
func TestGTKQuitWhileActiveSendsNoNotice(t *testing.T) {
	needGTK(t)
	app, b, log := quitNoticeApp(t)
	waitMain(t, "the window to become active", func() bool { return app.window.IsActive() })
	onMain(func() { app.ActivateAction("quit", nil) })
	onMain(func() {
		if len(log.events) != 0 {
			t.Errorf("notices from the active window: %q", log.events)
		}
		if n := openDialogs(app); n != 1 {
			t.Errorf("open dialogs = %d, want 1 (the question)", n)
		}
	})

	b.Emit(bus.Disconnected{})
	waitMain(t, "the window to see the end", func() bool { return !app.window.connected })
	activateOther(t, app)
	onMain(func() { app.ActivateAction("quit", nil) })
	waitMain(t, "the window to close", func() bool { return !app.window.IsVisible() })
	onMain(func() {
		if n := log.count("send "); n != 0 {
			t.Errorf("notices without a connection: %q", log.events)
		}
	})
}

// A repeated quit replaces the notice (same id) and asks no second
// question; answering the question, the window becoming active and the
// end of the connection each take the notice back.
func TestGTKQuitNoticeIsReplacedAndWithdrawn(t *testing.T) {
	needGTK(t)
	t.Run("answer", func(t *testing.T) {
		app, _, log := noticeShowing(t)
		onMain(func() {
			if log.events[0] != log.events[len(log.events)-1] {
				t.Errorf("the repeated notice differs: %q", log.events)
			}
			question(t, app).Close()
		})
		onMain(func() {
			if last := log.events[len(log.events)-1]; last != "withdraw quit" {
				t.Errorf("after the answer: %q", log.events)
			}
		})
	})
	t.Run("active", func(t *testing.T) {
		app, _, log := noticeShowing(t)
		onMain(func() { app.window.Present() })
		waitMain(t, "the notice to be withdrawn", func() bool {
			return log.events[len(log.events)-1] == "withdraw quit"
		})
	})
	t.Run("disconnected", func(t *testing.T) {
		app, b, log := noticeShowing(t)
		b.Emit(bus.Disconnected{})
		waitMain(t, "the notice to be withdrawn", func() bool {
			return !app.window.connected && log.events[len(log.events)-1] == "withdraw quit"
		})
	})
	t.Run("connect error", func(t *testing.T) {
		app, b, log := noticeShowing(t)
		b.Emit(bus.ConnectError{Text: "refused"})
		waitMain(t, "the notice to be withdrawn", func() bool {
			return !app.window.connected && log.events[len(log.events)-1] == "withdraw quit"
		})
	})
}

// question returns the open quit question.
func question(t *testing.T, app *App) *adw.AlertDialog {
	t.Helper()
	n := openDialogs(app)
	if n == 0 {
		t.Fatal("no question open")
	}
	alert, ok := app.window.Dialogs().Item(n - 1).Cast().(*adw.AlertDialog)
	if !ok {
		t.Fatal("the top dialog is not the question")
	}
	return alert
}

// Clicking the notice brings the window forward with the open question;
// with the question answered but still connected, it asks again.
func TestGTKQuitNoticeClickBringsWindowForward(t *testing.T) {
	needGTK(t)
	app, _, log := noticeShowing(t)
	onMain(func() { app.ActivateAction(showQuitAction, nil) })
	waitMain(t, "the window to come forward", func() bool { return app.window.IsActive() })
	onMain(func() {
		if n := openDialogs(app); n != 1 {
			t.Errorf("open dialogs = %d, want 1 (the question)", n)
		}
		if !app.window.IsVisible() {
			t.Error("the window closed")
		}
	})
	waitMain(t, "the notice to be withdrawn", func() bool {
		return log.events[len(log.events)-1] == "withdraw quit"
	})

	onMain(func() { question(t, app).Close() })
	waitMain(t, "the question to close", func() bool { return openDialogs(app) == 0 })
	activateOther(t, app)
	onMain(func() { app.ActivateAction(showQuitAction, nil) })
	waitMain(t, "the window to come forward again", func() bool { return app.window.IsActive() })
	onMain(func() {
		if n := openDialogs(app); n != 1 {
			t.Errorf("open dialogs after a click on the answered notice = %d, want 1 (asked again)", n)
		}
	})
}

// The notice's button leaves the server and quits without asking.
func TestGTKQuitNoticeButtonQuits(t *testing.T) {
	needGTK(t)
	app, b, log := noticeShowing(t)
	disconnects := make(chan struct{}, 4)
	t.Cleanup(bus.Subscribe(b, func(bus.DisconnectRequested) { disconnects <- struct{}{} }))
	onMain(func() { app.ActivateAction(quitAnywayAction, nil) })
	waitMain(t, "the window to close", func() bool { return !app.window.IsVisible() })
	waitMain(t, "the disconnect request", func() bool { return len(disconnects) == 1 })
	onMain(func() {
		if n := openDialogs(app); n != 0 {
			t.Errorf("%d dialogs still open", n)
		}
		if last := log.events[len(log.events)-1]; last != "withdraw quit" {
			t.Errorf("the notice was not withdrawn: %q", log.events)
		}
	})
}

// A notice that outlived its question quits nothing and leaves nobody:
// its button and its click only bring the window forward, the click with
// a new question only while connected.
func TestGTKStaleQuitNoticeOnlyBringsWindowForward(t *testing.T) {
	needGTK(t)
	app, b, _ := noticeShowing(t)
	disconnects := make(chan struct{}, 4)
	t.Cleanup(bus.Subscribe(b, func(bus.DisconnectRequested) { disconnects <- struct{}{} }))
	onMain(func() { question(t, app).Close() })
	waitMain(t, "the question to close", func() bool { return openDialogs(app) == 0 })
	activateOther(t, app)

	// Still connected, the question answered: the button does not quit.
	onMain(func() { app.ActivateAction(quitAnywayAction, nil) })
	waitMain(t, "the window to come forward", func() bool { return app.window.IsActive() })
	onMain(func() {
		if !app.window.IsVisible() || len(disconnects) != 0 || openDialogs(app) != 0 {
			t.Errorf("button after the answer: visible %v, disconnects %d, dialogs %d",
				app.window.IsVisible(), len(disconnects), openDialogs(app))
		}
	})

	// The connection ended: neither the click nor the button asks or quits.
	b.Emit(bus.Disconnected{})
	waitMain(t, "the window to see the end", func() bool { return !app.window.connected })
	for _, action := range []string{showQuitAction, quitAnywayAction} {
		activateOther(t, app)
		onMain(func() { app.ActivateAction(action, nil) })
		waitMain(t, "the window to come forward after "+action, func() bool { return app.window.IsActive() })
		onMain(func() {
			if !app.window.IsVisible() || len(disconnects) != 0 || openDialogs(app) != 0 {
				t.Errorf("%s without a connection: visible %v, disconnects %d, dialogs %d",
					action, app.window.IsVisible(), len(disconnects), openDialogs(app))
			}
		})
	}
}
