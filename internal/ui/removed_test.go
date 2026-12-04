package ui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/i18n"
)

// startPageText returns the start page's title and description.
func startPageText(app *App) (title, desc string) {
	onMain(func() {
		title, desc = app.window.empty.page.Title(), app.window.empty.page.Description()
	})
	return title, desc
}

// waitStartPage waits until the start page shows title.
func waitStartPage(t *testing.T, app *App, title string) {
	t.Helper()
	waitMain(t, "the start page to say "+title, func() bool {
		return app.window.empty.page.Title() == title && app.window.stack.VisibleChildName() == "empty"
	})
}

// The start page tells a kicked or banned user who removed them and why,
// the server's text as plain text, until the next connection starts.
func TestGTKStartPageShowsKickOrBan(t *testing.T) {
	const self = 5
	notConnected := i18n.Tr("Not connected")
	for _, tc := range []struct {
		name      string
		removed   bus.UserRemoved
		reason    bus.DisconnectReason
		wantTitle string
		wantDesc  string
	}{
		{
			name:      "kicked",
			removed:   bus.UserRemoved{Session: self, Actor: 9, ActorName: "Op <i>9</i>", Reason: "<b>spam</b> & more", Kicked: true},
			reason:    bus.DisconnectKicked,
			wantTitle: i18n.Tr("Kicked From the Server"),
			wantDesc:  "By Op <i>9</i>\nReason: <b>spam</b> & more",
		},
		{
			name:      "banned without a reason",
			removed:   bus.UserRemoved{Session: self, Actor: 9, ActorName: "Op", Kicked: true, Banned: true},
			reason:    bus.DisconnectBanned,
			wantTitle: i18n.Tr("Banned From the Server"),
			wantDesc:  "By Op",
		},
		{
			name:      "kicked by the server",
			removed:   bus.UserRemoved{Session: self, Reason: "idle", Kicked: true},
			reason:    bus.DisconnectKicked,
			wantTitle: i18n.Tr("Kicked From the Server"),
			wantDesc:  "Reason: idle",
		},
		{
			name:      "someone else kicked, then the connection lost",
			removed:   bus.UserRemoved{Session: self + 1, Actor: 9, ActorName: "Op", Reason: "spam", Kicked: true},
			reason:    bus.DisconnectError,
			wantTitle: notConnected,
			wantDesc:  i18n.Tr("Join a Mumble server to start talking."),
		},
		{
			name:      "someone else kicked, then the user without details",
			removed:   bus.UserRemoved{Session: self + 1, Actor: 9, ActorName: "Op", Reason: "spam", Kicked: true},
			reason:    bus.DisconnectKicked,
			wantTitle: i18n.Tr("Kicked From the Server"),
			wantDesc:  "",
		},
		{
			name:      "data from the server could not be handled",
			removed:   bus.UserRemoved{Session: self + 1, Actor: 9, ActorName: "Op", Reason: "spam", Kicked: true},
			reason:    bus.DisconnectServerData,
			wantTitle: i18n.Tr("Connection Closed"),
			wantDesc:  i18n.Tr("The connection was closed because of an error in the data from the server."),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			needGTK(t)
			app, b := testApp(t)
			b.Emit(bus.Connected{SelfSession: self})
			waitMain(t, "the window to see the connection", func() bool { return app.window.connected })
			b.Emit(tc.removed)
			b.Emit(bus.Disconnected{Reason: tc.reason})
			waitStartPage(t, app, tc.wantTitle)
			_, desc := startPageText(app)
			if want := glib.MarkupEscapeText(tc.wantDesc); desc != want {
				t.Errorf("description %q, want %q", desc, want)
			}

			b.Emit(bus.ConnectionStarting{})
			waitStartPage(t, app, notConnected)
			if _, desc := startPageText(app); desc != i18n.Tr("Join a Mumble server to start talking.") {
				t.Errorf("after a new start the description is %q", desc)
			}
		})
	}
}

// A kick in one connection does not label a later, ordinary disconnect.
func TestGTKStartPageForgetsAnOldKick(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	b.Emit(bus.Connected{SelfSession: 5})
	b.Emit(bus.UserRemoved{Session: 5, ActorName: "Op", Reason: "spam", Kicked: true})
	b.Emit(bus.Disconnected{Reason: bus.DisconnectKicked})
	waitStartPage(t, app, i18n.Tr("Kicked From the Server"))
	b.Emit(bus.Connected{SelfSession: 5})
	waitMain(t, "the window to see the connection", func() bool { return app.window.connected })
	b.Emit(bus.Disconnected{Reason: bus.DisconnectKicked})
	waitStartPage(t, app, i18n.Tr("Kicked From the Server"))
	if _, desc := startPageText(app); desc != "" {
		t.Errorf("a second kick without details shows %q from the first", desc)
	}
	b.Emit(bus.Connected{SelfSession: 5})
	waitMain(t, "the window to see the connection", func() bool { return app.window.connected })
	b.Emit(bus.Disconnected{Reason: bus.DisconnectError})
	waitStartPage(t, app, i18n.Tr("Not connected"))
}
