package ui

import (
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/admin"
)

// editChannelName opens the channel dialog on the main window and types a
// new name into it, unsaved.
func editChannelName(t *testing.T, app *App, b *bus.Bus, name string) {
	t.Helper()
	info := bus.ChannelInfo{ID: 5, Name: "Lobby", Serial: 5}
	b.Emit(bus.ChannelAdded{Channel: info})
	waitMain(t, "the channel", func() bool { return info.Ref().Known(b.State()) })
	onMain(func() {
		admin.ShowChannelEditor(app.window, b, info, admin.PageGeneral)
	})
	var row *adw.EntryRow
	waitMain(t, "the channel dialog", func() bool {
		if d := app.window.VisibleDialog(); d != nil {
			row = entryRowTitled(d, "Name")
		}
		return row != nil
	})
	onMain(func() { row.SetText(name) })
}

// entryRowTitled finds the entry row titled title below w.
func entryRowTitled(w gtk.Widgetter, title string) *adw.EntryRow {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if r, ok := coreglib.BaseObject(c).Cast().(*adw.EntryRow); ok && r.Title() == title {
			return r
		}
		if r := entryRowTitled(c, title); r != nil {
			return r
		}
	}
	return nil
}

// topQuestion waits for the topmost dialog to be a question with heading
// and returns it.
func topQuestion(t *testing.T, app *App, heading string) *adw.AlertDialog {
	t.Helper()
	var q *adw.AlertDialog
	waitMain(t, "the question "+heading, func() bool {
		if n := openDialogs(app); n > 0 {
			q, _ = app.window.Dialogs().Item(n - 1).Cast().(*adw.AlertDialog)
		}
		return q != nil && q.Heading() == heading
	})
	return q
}

// quitWays are the ways to quit that settle open dialogs first: Ctrl+Q
// and the launcher's Quit (both the quit action). Closing the window is
// not one: libadwaita hands it to the open dialog (see
// TestGTKWindowCloseAsksAboutUnsavedChanges).
var quitWays = []struct {
	name string
	quit func(app *App)
}{
	{"quit", func(app *App) { app.ActivateAction("quit", nil) }},
}

// Closing the window with unsaved changes in the channel dialog asks
// about them too: libadwaita closes the open dialog instead of the window,
// so after Discard the dialog is closed and the window stays.
func TestGTKWindowCloseAsksAboutUnsavedChanges(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	editChannelName(t, app, b, "Lobby 2")
	onMain(func() { app.window.Close() })
	q := topQuestion(t, app, "Save Changes?")
	onMain(func() { clickResponse(t, q, "_Discard") })
	waitMain(t, "the channel dialog to close", func() bool { return openDialogs(app) == 0 })
	onMain(func() {
		if !app.window.IsVisible() {
			t.Error("the window closed")
		}
	})
}

// Quitting or closing the window with unsaved changes in the channel
// dialog asks about them first; Discard then quits.
func TestGTKQuitAsksAboutUnsavedChangesThenQuits(t *testing.T) {
	needGTK(t)
	for _, way := range quitWays {
		t.Run(way.name, func(t *testing.T) {
			app, b := testApp(t)
			editChannelName(t, app, b, "Lobby 2")
			w := app.window
			onMain(func() { way.quit(app) })
			q := topQuestion(t, app, "Save Changes?")
			onMain(func() {
				if !w.IsVisible() {
					t.Error("the window closed before the answer")
				}
				clickResponse(t, q, "_Discard")
			})
			waitMain(t, "the window to close", func() bool { return !w.IsVisible() })
		})
	}
}

// Continue Editing stops quitting: window and dialog stay with the input, and
// quitting again asks again.
func TestGTKQuitCancelledByTheUnsavedQuestion(t *testing.T) {
	needGTK(t)
	for _, way := range quitWays {
		t.Run(way.name, func(t *testing.T) {
			app, b := testApp(t)
			editChannelName(t, app, b, "Lobby 2")
			onMain(func() { way.quit(app) })
			q := topQuestion(t, app, "Save Changes?")
			onMain(func() { q.Close() }) // Escape = Continue Editing
			waitMain(t, "the question to close", func() bool { return openDialogs(app) == 1 })
			onMain(func() {
				if !app.window.IsVisible() {
					t.Fatal("the window closed")
				}
				if r := entryRowTitled(app.window.VisibleDialog(), "Name"); r == nil || r.Text() != "Lobby 2" {
					t.Error("the channel dialog lost its input")
				}
				way.quit(app)
			})
			topQuestion(t, app, "Save Changes?")
		})
	}
}

// Save sends the change and then quits; a save that cannot save (empty
// name) stops quitting.
func TestGTKQuitAfterSavingUnsavedChanges(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	edits := make(chan bus.ChannelEditRequested, 4)
	t.Cleanup(bus.Subscribe(b, func(ev bus.ChannelEditRequested) { edits <- ev }))

	editChannelName(t, app, b, "")
	onMain(func() { app.ActivateAction("quit", nil) })
	q := topQuestion(t, app, "Save Changes?")
	onMain(func() { clickResponse(t, q, "_Save") })
	waitMain(t, "the question to close", func() bool { return openDialogs(app) <= 1 })
	onMain(func() {
		if !app.window.IsVisible() || openDialogs(app) != 1 {
			t.Fatalf("after a failed save: window visible %v, %d dialogs; want the window with the channel dialog",
				app.window.IsVisible(), openDialogs(app))
		}
		entryRowTitled(app.window.VisibleDialog(), "Name").SetText("Lobby 2")
		app.ActivateAction("quit", nil)
	})
	q = topQuestion(t, app, "Save Changes?")
	w := app.window
	onMain(func() { clickResponse(t, q, "_Save") })
	waitMain(t, "the window to close", func() bool { return !w.IsVisible() })
	waitMain(t, "the saved name", func() bool { return len(edits) > 0 })
	if ev := <-edits; ev.Name == nil || *ev.Name != "Lobby 2" {
		t.Errorf("sent %+v, want the name Lobby 2", ev)
	}
}

// Connected, Discard leads on to the question about quitting while
// connected.
func TestGTKQuitWhileConnectedAsksAboutChangesFirst(t *testing.T) {
	needGTK(t)
	for _, way := range quitWays {
		t.Run(way.name, func(t *testing.T) {
			app, b := testApp(t)
			b.Emit(bus.Connected{})
			waitMain(t, "the window to see the connection", func() bool { return app.window.connected })
			editChannelName(t, app, b, "Lobby 2")
			onMain(func() { way.quit(app) })
			q := topQuestion(t, app, "Save Changes?")
			onMain(func() { clickResponse(t, q, "_Discard") })
			topQuestion(t, app, "Quit Murmel?")
			onMain(func() {
				if !app.window.IsVisible() {
					t.Error("the window closed without the question about the connection")
				}
			})
		})
	}
}

// clickResponse clicks the response button labelled label in q, as the
// user does (emitting "response" alone would leave q open).
func clickResponse(t *testing.T, q *adw.AlertDialog, label string) {
	t.Helper()
	var find func(w gtk.Widgetter) *gtk.Button
	find = func(w gtk.Widgetter) *gtk.Button {
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			if b, ok := coreglib.BaseObject(c).Cast().(*gtk.Button); ok && b.Label() == label {
				return b
			}
			if b := find(c); b != nil {
				return b
			}
		}
		return nil
	}
	b := find(q)
	if b == nil {
		t.Errorf("no button %q in the question", label) // on the main loop: no Fatal
		return
	}
	b.Emit("clicked")
}
