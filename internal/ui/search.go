package ui

import (
	"github.com/diamondburned/gotk4/pkg/gio/v2"

	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/searchprovider"
)

// searchInactivity is how long Murmel keeps running after the shell's last
// search call when the search started it without a window (milliseconds;
// it applies only to a start by D-Bus).
const searchInactivity = 10_000

// ExportSearchProvider offers the saved connections to the GNOME Shell
// search on conn, the session bus the application registers on. Call it
// before Run, so the provider answers as soon as the application's name is
// owned.
func (a *App) ExportSearchProvider(conn *gio.DBusConnection) error {
	a.SetInactivityTimeout(searchInactivity)
	p := &searchprovider.Provider{
		Servers: a.settings.Servers,
		Shown: func() (searchprovider.Shown, bool) {
			if a.searchShown == nil {
				return searchprovider.Shown{}, false
			}
			return a.searchShown()
		},
		Activate: a.activateSearchResult,
		Launch:   func() { a.ActivateAction("connect", nil) },
		Hold:     a.Hold,
		Release:  a.Release,
	}
	return p.Export(conn)
}

// OnSearch installs what a search result needs from the connection: the
// connection the user interface shows, and connecting to a chosen saved
// connection. The connection controller points these at its own.
func (a *App) OnSearch(shown func() (searchprovider.Shown, bool), connect func(e settings.ServerEntry)) {
	a.searchShown, a.searchConnect = shown, connect
}

// activateSearchResult brings the window forward and connects to the
// chosen saved connection; one that is no longer saved only shows the
// window.
func (a *App) activateSearchResult(e settings.ServerEntry, ok bool) {
	a.ensureWindow()
	if ok && a.searchConnect != nil {
		a.searchConnect(e)
	}
}
