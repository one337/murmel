package ui

import (
	"context"
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui/bustest"
	"github.com/one337/murmel/internal/ui/searchprovider"
)

// A search result chosen while Murmel runs without a window, as after a
// start by the search, opens the window and connects to the saved
// connection; the Murmel icon of the results opens the Server Manager.
func TestGTKSearchResultOpensTheWindowAndConnects(t *testing.T) {
	needGTK(t)
	addr := bustest.Start(t, "")
	st := settings.NewMemory()
	saved := settings.ServerEntry{Label: "Game Night", Host: "voice.example.org", Port: 64738, Username: "anna"}
	st.SetServers([]settings.ServerEntry{saved})
	b := bus.New(nil)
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

	var app *App
	var connected []settings.ServerEntry
	var requests []ConnectRequest
	var dest string
	onMain(func() {
		app = NewApp(st, b, audiotest.Opener{})
		app.SetFlags(app.Flags() | gio.ApplicationNonUnique)
		app.OnWindowCreated(func(*Window) {
			app.OnConnect(func(req ConnectRequest) { requests = append(requests, req) })
			app.OnSearch(SearchHandlers{
				Shown: func() (searchprovider.Shown, bool) { return searchprovider.Shown{}, false },
				Connect: func(e settings.ServerEntry, front bool) bool {
					if !front {
						t.Error("the new window is not in front")
					}
					connected = append(connected, e)
					return false
				},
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
	if app.InactivityTimeout() != searchInactivity {
		t.Errorf("inactivity timeout %d ms, want %d", app.InactivityTimeout(), searchInactivity)
	}

	client := dial()
	call := func(method string, args ...*glib.Variant) {
		t.Helper()
		if _, err := client.CallSync(context.Background(), dest, searchprovider.ObjectPath, "org.gnome.Shell.SearchProvider2", method,
			glib.NewVariantTuple(args), nil, gio.DBusCallFlagsNoAutoStart, 5000); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
	reply, err := client.CallSync(context.Background(), dest, searchprovider.ObjectPath, "org.gnome.Shell.SearchProvider2", "GetInitialResultSet",
		glib.NewVariantTuple([]*glib.Variant{glib.NewVariantStrv([]string{"game"})}), nil, gio.DBusCallFlagsNoAutoStart, 5000)
	if err != nil {
		t.Fatal(err)
	}
	ids := reply.ChildValue(0).Strv()
	if len(ids) != 1 {
		t.Fatalf("results %q, want the saved connection", ids)
	}
	onMain(func() {
		if app.window != nil {
			t.Error("the window exists before a result is chosen")
		}
	})

	call("ActivateResult", glib.NewVariantString(ids[0]), glib.NewVariantStrv([]string{"game"}), glib.NewVariantUint32(0))
	waitMain(t, "the window with the connection", func() bool {
		return app.window != nil && app.window.IsVisible() && len(connected) == 1
	})
	onMain(func() {
		if !slices.Equal(connected, []settings.ServerEntry{saved}) {
			t.Errorf("connected to %+v, want %+v", connected, saved)
		}
	})

	call("LaunchSearch", glib.NewVariantStrv([]string{"game"}), glib.NewVariantUint32(0))
	waitMain(t, "the Server Manager", func() bool { return len(requests) == 1 })
	onMain(func() {
		if r := requests[0]; r.Host != "" || r.Port != 0 || r.Username != "" || r.Password != "" || r.ChannelPath != nil {
			t.Errorf("request %+v, want the empty Server Manager", requests[0])
		}
	})
}
