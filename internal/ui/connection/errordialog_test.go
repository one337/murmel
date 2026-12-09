package connection

import (
	"testing"

	"github.com/one337/murmel/internal/settings"
)

// A connection that fails ends in a dialog whose only answer, OK, is
// both what Enter and what Escape choose.
func TestGTKErrorDialogResponses(t *testing.T) {
	needGTK(t)
	e := settings.ServerEntry{Name: "u@127.0.0.1:1", Host: "127.0.0.1", Port: 1, Username: "u"}
	s := quickSession(t, e)
	onMain(func() { s.ctrl.quick.list.Emit("row-activated", s.ctrl.quick.rows[0].row) })
	waitUntil(t, "the error dialog", func() bool {
		a := shownAlert(s)
		return a != nil && a.HasResponse("ok")
	})
	onMain(func() {
		a := shownAlertNow(s)
		if a.DefaultResponse() != "ok" || a.CloseResponse() != "ok" {
			t.Errorf("%q: default %q, close %q; want ok for both", a.Heading(), a.DefaultResponse(), a.CloseResponse())
		}
	})
}
