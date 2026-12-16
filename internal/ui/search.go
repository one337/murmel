package ui

import (
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/searchprovider"
)

// searchInactivity is how long Murmel keeps running after the shell's last
// search call when the search started it without a window (milliseconds).
// Once the window has been open, closing it ends Murmel at once.
const searchInactivity = 10_000

// searchFrontWait is how long a chosen search result waits for the window
// to become active (milliseconds). While the overview is open the window
// is not active even when it is in front; the shell closes the overview
// right after the choice, and the window that was in front becomes active
// again, about 300 ms after the click; the wait allows twice that.
const searchFrontWait = 600

// SearchHandlers connect the GNOME Shell search to the connection.
type SearchHandlers struct {
	// Shown is the connection the user interface shows (ok false: none).
	Shown func() (searchprovider.Shown, bool)
	// Connect connects to the chosen saved connection e. front tells
	// whether the window was active once the overview closed; when it was
	// not, Murmel tells by notification instead of bringing the window
	// forward. It reports whether the window should come forward.
	Connect func(e settings.ServerEntry, front bool) (show bool)
	// ShowSwitch asks in the window whether to switch, after a click on
	// the notification that offers the switch.
	ShowSwitch func()
	// SwitchNow switches without asking, from the notification's button;
	// false when the offer no longer holds.
	SwitchNow func() bool
}

// ExportSearchProvider offers the saved connections to the GNOME Shell
// search on conn, the session bus the application registers on. Call it
// before Run, so the provider answers as soon as the application's name is
// owned.
func (a *App) ExportSearchProvider(conn *gio.DBusConnection) error {
	a.SetInactivityTimeout(searchInactivity)
	p := &searchprovider.Provider{
		Servers: a.settings.Servers,
		Shown: func() (searchprovider.Shown, bool) {
			if a.search.Shown == nil {
				return searchprovider.Shown{}, false
			}
			return a.search.Shown()
		},
		Activate: a.activateSearchResult,
		Launch:   func() { a.ActivateAction("connect", nil) },
		Hold:     a.Hold,
		Release:  a.Release,
	}
	return p.Export(conn)
}

// OnSearch installs what a search result needs from the connection. The
// connection controller points these at its own.
func (a *App) OnSearch(h SearchHandlers) { a.search = h }

// activateSearchResult connects to the chosen saved connection once it is
// clear whether the window is in front; one that is no longer saved only
// shows the window. Without a window, as after a start by the search, the
// window opens first.
func (a *App) activateSearchResult(e settings.ServerEntry, ok bool) {
	if a.window == nil || !ok || a.search.Connect == nil {
		// Without a window yet, creating it installs the search handlers.
		if !a.ensureWindow() {
			return
		}
		if !ok || a.search.Connect == nil {
			return
		}
	}
	a.whenFront(func(front bool) {
		if !front && !a.searchNotice.ready() {
			// Nobody to show a notification: the window comes forward
			// as far as the desktop lets it.
			a.window.Present()
			front = true
		}
		if a.search.Connect(e, front) {
			a.window.Present()
		}
	})
}

// whenFront calls done once the window is active (front true), or with
// false when it stays inactive for searchFrontWait. A later call replaces
// an earlier one that still waits.
func (a *App) whenFront(done func(front bool)) {
	a.searchFront++
	gen := a.searchFront
	w := a.window
	if w.IsActive() {
		done(true)
		return
	}
	var handler glib.SignalHandle
	var timer glib.SourceHandle
	finished := false
	finish := func(front bool) {
		if finished {
			return
		}
		finished = true
		w.HandlerDisconnect(handler)
		if front {
			glib.SourceRemove(timer)
		}
		if gen == a.searchFront && a.window == w {
			done(front)
		}
	}
	handler = w.NotifyProperty("is-active", func() {
		if w.IsActive() {
			finish(true)
		}
	})
	timer = glib.TimeoutAdd(searchFrontWait, func() bool {
		finish(false)
		return false
	})
}
