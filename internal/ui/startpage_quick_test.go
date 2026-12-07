package ui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
)

// quickView is what the start page shows of the quick connections.
type quickView struct {
	shown     bool // the quick connections
	suggested bool // the main button is the suggested action
}

func viewQuick(app *App) (v quickView) {
	onMain(func() {
		s := app.window.empty
		v = quickView{shown: s.quick.holder.IsVisible(), suggested: s.main.HasCSSClass("suggested-action")}
	})
	return v
}

// The quick connections show while not connected, also after a kick or a
// lost connection, but not while a reconnect waits or tries; Server
// Manager… is the suggested action only without them, Try Now always.
func TestGTKStartPageQuickConnections(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	onMain(func() {
		app.window.QuickConnections().Set(gtk.NewLabel("quick connections"))
		app.window.SetQuickConnectionCount(2)
	})
	want := func(what string, v quickView) {
		t.Helper()
		waitMain(t, what, func() bool { return true })
		if got := viewQuick(app); got != v {
			t.Errorf("%s: %+v, want %+v", what, got, v)
		}
	}
	want("not connected", quickView{shown: true})

	b.Emit(bus.Connected{SelfSession: 5})
	waitMain(t, "the connection", func() bool { return app.window.connected })
	b.Emit(bus.Disconnected{Reason: bus.DisconnectError})
	b.Emit(bus.Reconnecting{Server: "voice.example:64738", Next: time.Now().Add(30 * time.Second)})
	waitMain(t, "the wait", func() bool { return app.window.empty.reconnecting })
	want("while a reconnect waits", quickView{shown: false, suggested: true})
	b.Emit(bus.ConnectionStarting{Reconnect: true})
	want("while a reconnect tries", quickView{shown: false, suggested: true})
	b.Emit(bus.ReconnectEnded{})
	waitMain(t, "the end", func() bool { return !app.window.empty.reconnecting })
	want("after the reconnect", quickView{shown: true})

	b.Emit(bus.Connected{SelfSession: 5})
	waitMain(t, "the connection", func() bool { return app.window.connected })
	b.Emit(bus.Disconnected{Reason: bus.DisconnectKicked})
	waitMain(t, "the kick", func() bool { return !app.window.connected })
	want("after a kick", quickView{shown: true})

	onMain(func() { app.window.SetQuickConnectionCount(0) })
	want("without quick connections", quickView{shown: false, suggested: true})
}
