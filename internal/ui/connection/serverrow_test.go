package connection

import (
	"errors"
	"testing"
	"time"

	"github.com/one337/murmel/internal/protocol/gumble"
	"github.com/one337/murmel/internal/settings"
)

// A server row shows the server's answer to a ping in the row: the users
// online, a green dot and the version in the tooltip; without an answer a
// red dot and no users.
func TestGTKServerRowShowsThePingAnswer(t *testing.T) {
	needGTK(t)
	onMain(func() {
		r := newServerRow(settings.ServerEntry{Name: "alice@one.invalid", Host: "one.invalid", Port: 64738, Username: "alice"})
		if r.row.Title() != "alice@one.invalid" || r.row.Subtitle() != "one.invalid:64738" {
			t.Errorf("row shows %q / %q", r.row.Title(), r.row.Subtitle())
		}
		if !r.status.IsAncestor(r.row) {
			t.Error("the server's status is not part of the row")
			return
		}
		if !r.dot.HasCSSClass("checking") {
			t.Error("a new row does not show that the server is being checked")
		}

		r.showPing(&gumble.PingResponse{
			Ping: 12 * time.Millisecond, ConnectedUsers: 5, MaximumUsers: 100,
			Version: gumble.Version{V2: 1<<48 | 5<<32},
		}, nil)
		if !r.users.IsVisible() || r.users.Text() != "5/100" {
			t.Errorf("users shown %v %q, want 5/100", r.users.IsVisible(), r.users.Text())
		}
		if !r.dot.HasCSSClass("connected") || r.dot.HasCSSClass("checking") {
			t.Error("an answering server has no green dot")
		}
		if tip := r.status.TooltipText(); tip != "Mumble 1.5 · 5 of 100 users · 12 ms" {
			t.Errorf("tooltip %q", tip)
		}

		r.showPing(nil, errors.New("no answer"))
		if r.users.IsVisible() || !r.dot.HasCSSClass("disconnected") || r.dot.HasCSSClass("connected") {
			t.Error("a server without an answer still shows users or a green dot")
		}
	})
}
