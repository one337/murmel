package ui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"

	"github.com/one337/murmel/internal/bus"
)

// The notice that something was not sent waits for the dialogs over the
// window to close, and stays when another server is connected meanwhile.
func TestGTKNotSentNoticeIsSeen(t *testing.T) {
	needGTK(t)
	app, b := testApp(t)
	onMain(func() { app.window.Present() })
	shows := func(text string) (on bool) { onMain(func() { on = hasLabel(app.window.toasts, text) }); return on }

	onMain(func() { // one that stays, like the missing audio device
		stays := adw.NewToast("stays")
		stays.SetTimeout(0)
		app.window.toasts.AddToast(stays)
	})
	b.Emit(bus.NotSent{Text: "first"})
	waitMain(t, "the notice", func() bool { return hasLabel(app.window.toasts, "first") })
	b.Emit(bus.Disconnected{})
	b.Emit(bus.Connected{Conn: 2, SelfSession: testSelf, Users: []bus.UserInfo{{Session: testSelf}}})
	waitMain(t, "the other server", func() bool { return app.window.connected })
	if !shows("first") {
		t.Error("the notice went with the change of the server")
	}

	app2, b2 := testApp(t)
	var below, above *adw.Dialog
	onMain(func() {
		app2.window.Present()
		below, above = adw.NewDialog(), adw.NewDialog()
		below.Present(app2.window)
		above.Present(app2.window)
	})
	app = app2
	b2.Emit(bus.NotSent{Text: "second"})
	time.Sleep(200 * time.Millisecond)
	if shows("second") {
		t.Error("the notice shows under the dialogs")
	}
	onMain(func() { above.ForceClose() })
	time.Sleep(400 * time.Millisecond)
	if shows("second") {
		t.Error("the notice shows under the lower dialog")
	}
	onMain(func() { below.ForceClose() })
	waitMain(t, "the notice", func() bool { return hasLabel(app2.window.toasts, "second") })
}
