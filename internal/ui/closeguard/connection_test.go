package closeguard

import (
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"

	"github.com/one337/murmel/internal/bus"
)

// A question closes with the close response when its user leaves or the
// connection ends, with one notice that says which. Answered, or while
// others come and go, it says nothing.
func TestGTKQuestionClosesWithoutItsSubject(t *testing.T) {
	needGTK(t)
	anna, berta := bus.UserInfo{Session: 2, Serial: 5, Name: "Anna"}, bus.UserInfo{Session: 2, Serial: 6, Name: "Berta"}
	world := bus.Connected{Conn: 1, SelfSession: 1, Users: []bus.UserInfo{{Session: 1, Serial: 4}, anna, {Session: 3, Serial: 7}}}
	for _, tc := range []struct {
		name   string
		events []bus.Event
		answer bool
		want   string // the notice
		closed bool
	}{
		{"another user leaves", []bus.Event{bus.UserRemoved{Session: 3}}, false, "", false},
		{"the user leaves", []bus.Event{bus.UserRemoved{Session: 2}}, false, "gone", true},
		{"the session goes to another", []bus.Event{bus.UserRemoved{Session: 2}, bus.UserAdded{User: berta}}, false, "gone", true},
		{"the connection ends", []bus.Event{bus.Disconnected{}}, false, "ended", true},
		{"another server", []bus.Event{bus.Disconnected{}, bus.Connected{Conn: 2, Users: []bus.UserInfo{berta}}}, false, "ended", true},
		{"answered, then the user leaves", []bus.Event{bus.UserRemoved{Session: 2}}, true, "", false},
	} {
		b := bus.New(nil)
		b.Emit(world)
		for deadline := time.Now().Add(5 * time.Second); len(b.State().Users) != 3; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("not connected")
			}
		}
		var mu sync.Mutex
		var notices, responses []string
		stop := bus.Subscribe(b, func(ev bus.NotSent) { mu.Lock(); notices = append(notices, ev.Text); mu.Unlock() })
		var win *adw.Window
		onMain(func() {
			win = adw.NewWindow()
			win.Present()
			q := adw.NewAlertDialog("Kick?", "")
			q.AddResponse("cancel", "Cancel")
			q.AddResponse("kick", "Kick")
			q.SetCloseResponse("cancel")
			q.ConnectResponse(func(r string) { responses = append(responses, r) })
			CloseWithout(q, b, anna.Ref(), Texts{Ended: "ended", Gone: "gone"})
			q.Present(win)
			if tc.answer { // the dialog closes after the response
				q.Emit("response", "kick")
			}
		})
		for _, ev := range tc.events {
			b.Emit(ev)
		}
		time.Sleep(150 * time.Millisecond)
		var open bool
		onMain(func() { open = win.VisibleDialog() != nil })
		mu.Lock()
		got := ""
		for _, n := range notices {
			got += n
		}
		mu.Unlock()
		if got != tc.want || open == tc.closed {
			t.Errorf("%s: notices %q, open %v; want %q, %v", tc.name, got, open, tc.want, !tc.closed)
		}
		if tc.closed && (len(responses) != 1 || responses[0] != "cancel") {
			t.Errorf("%s: responses %q, want cancel", tc.name, responses)
		}
		stop()
		onMain(win.Destroy)
		b.Close()
	}
}
