package ui

import (
	"fmt"
	"log/slog"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/i18n"
)

// The quit notice answers a quit request that reaches the window while it
// is not active, for example from the launcher: the question may be out of
// sight there, so a notification says that the connection keeps Murmel
// open. It is not one of the event notifications and their settings do not
// apply. Clicking it brings the window with the question forward; its
// button quits at once.
const (
	notificationIDQuit = "quit"
	showQuitAction     = "show-quit"
	quitAnywayAction   = "quit-anyway"
)

// quitNotice delivers and withdraws the quit notice; functions so tests
// can replace them. send reports whether the notice went out.
type quitNotice struct {
	send     func(id, title, body string) bool
	withdraw func(id string)
}

func newQuitNotice(app *App) quitNotice {
	return quitNotice{
		send: func(id, title, body string) bool {
			if app.DBusConnection() == nil {
				slog.Debug("notification not sent: no session bus", "id", id)
				return false
			}
			n := gio.NewNotification(title)
			n.SetBody(body)
			n.SetPriority(gio.NotificationPriorityHigh)
			n.SetDefaultAction("app." + showQuitAction)
			n.AddButton(i18n.Tr("Quit Anyway"), "app."+quitAnywayAction)
			app.SendNotification(id, n)
			return true
		},
		withdraw: func(id string) { app.WithdrawNotification(id) },
	}
}

// registerQuitNoticeActions adds the actions of the notice's click and
// button. A notice that outlived its question (it is withdrawn then, but a
// desktop may keep it) only brings the window forward.
func (a *App) registerQuitNoticeActions() {
	show := gio.NewSimpleAction(showQuitAction, nil)
	show.ConnectActivate(func(*glib.Variant) {
		if a.window != nil {
			a.window.showQuit()
		}
	})
	a.AddAction(show)

	anyway := gio.NewSimpleAction(quitAnywayAction, nil)
	anyway.ConnectActivate(func(*glib.Variant) {
		if a.window == nil {
			return
		}
		if a.window.quitAsking {
			a.window.quitNow()
			return
		}
		a.window.Present()
	})
	a.AddAction(anyway)
}

// noticeQuit sends the quit notice when the window is not active and
// reports whether it went out; a repeated quit replaces it.
func (w *Window) noticeQuit() bool {
	if w.IsActive() {
		return false
	}
	if !w.app.quitNotice.send(notificationIDQuit, i18n.Tr("Murmel is still connected"),
		// TRANSLATORS: %s is the server's name as the sidebar header shows it.
		fmt.Sprintf(i18n.Tr("Quitting ends the connection to “%s”."), w.serverTitle.Title())) {
		return false
	}
	w.quitNoticed = true
	return true
}

// withdrawQuitNotice takes the quit notice back once it is no longer
// needed: the question is answered, the window is active or the
// connection ended.
func (w *Window) withdrawQuitNotice() {
	if !w.quitNoticed {
		return
	}
	w.quitNoticed = false
	w.app.quitNotice.withdraw(notificationIDQuit)
}

// showQuit brings the window forward with the quit question while the
// connection still keeps Murmel open, else only the window.
func (w *Window) showQuit() {
	if w.connected && !w.quitConfirmed && !w.quitAsking {
		w.confirmQuit(true)
		return
	}
	w.Present()
}
