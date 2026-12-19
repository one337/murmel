package ui

import (
	"log/slog"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/i18n"
)

// The search notice tells about a search result chosen while the window
// stays behind another one: the shell gives no permission to bring it
// forward, so a question or dialog there would be out of sight. It is not
// one of the event notifications and their settings do not apply. A newer
// one replaces the one showing.
const (
	notificationIDSearch = "search"
	showSwitchAction     = "show-switch"
	switchNowAction      = "switch-now"
)

// SearchNotice is a search notice. Switch marks the offer to switch
// servers: a click brings the window with the question forward, its
// button switches at once. Any other brings the window forward on a click
// and is withdrawn once the window is active.
type SearchNotice struct {
	Title, Body string
	Switch      bool
}

// searchNoticeKind is the kind of search notice that may be showing.
type searchNoticeKind int

const (
	searchNoticeNone searchNoticeKind = iota
	searchNoticeSwitch
	searchNoticeOther
)

// searchNotice delivers and withdraws the search notice; functions so
// tests can replace them. ready reports whether a notice can go out.
type searchNotice struct {
	ready    func() bool
	send     func(id string, n SearchNotice)
	withdraw func(id string)
}

func newSearchNotice(app *App) searchNotice {
	return searchNotice{
		ready: func() bool { return app.DBusConnection() != nil },
		send: func(id string, sn SearchNotice) {
			n := gio.NewNotification(sn.Title)
			if sn.Body != "" {
				n.SetBody(sn.Body)
			}
			n.SetPriority(gio.NotificationPriorityHigh)
			// A click comes to Murmel as an action, with the shell's
			// permission to bring the window forward.
			n.SetDefaultAction("app." + showSwitchAction)
			if sn.Switch {
				n.AddButton(i18n.Tr("Switch"), "app."+switchNowAction)
			}
			app.SendNotification(id, n)
		},
		withdraw: func(id string) { app.WithdrawNotification(id) },
	}
}

// SendSearchNotice shows n in place of the search notice showing. It
// reports false, sending nothing, while the window is active (the user
// sees the window) or without a session bus.
func (a *App) SendSearchNotice(n SearchNotice) bool {
	if a.window != nil && a.window.IsActive() {
		return false
	}
	if !a.searchNotice.ready() {
		slog.Debug("notification not sent: no session bus", "id", notificationIDSearch)
		return false
	}
	a.searchNotice.send(notificationIDSearch, n)
	a.searchNoticeKind = searchNoticeOther
	if n.Switch {
		a.searchNoticeKind = searchNoticeSwitch
	}
	return true
}

// WithdrawSearchNotice takes the search notice back.
func (a *App) WithdrawSearchNotice() {
	if a.searchNoticeKind == searchNoticeNone {
		return
	}
	a.searchNoticeKind = searchNoticeNone
	a.searchNotice.withdraw(notificationIDSearch)
}

// watchSearchNotice withdraws a notice other than the switch offer once w
// is active: the user sees what it told. The offer stays, it still asks.
func (a *App) watchSearchNotice(w *Window) {
	w.NotifyProperty("is-active", func() {
		if w.IsActive() && a.searchNoticeKind == searchNoticeOther {
			a.WithdrawSearchNotice()
		}
	})
}

// registerSearchNoticeActions adds the actions of a notice's click and of
// the switch offer's button. Without an offer that holds (it is withdrawn
// then, but a desktop may keep it) they only bring the window forward.
func (a *App) registerSearchNoticeActions() {
	show := gio.NewSimpleAction(showSwitchAction, nil)
	show.ConnectActivate(func(*glib.Variant) {
		if a.ensureWindow() && a.search.ShowSwitch != nil {
			a.search.ShowSwitch()
		}
	})
	a.AddAction(show)

	now := gio.NewSimpleAction(switchNowAction, nil)
	now.ConnectActivate(func(*glib.Variant) {
		if a.search.SwitchNow == nil || !a.search.SwitchNow() {
			a.ensureWindow()
		}
	})
	a.AddAction(now)
}
