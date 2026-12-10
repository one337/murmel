package chat

import (
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/a11ytest"
	"github.com/one337/murmel/internal/ui/clock"
)

// TestGTKMessageRowsHaveAName: a message row is named for screen readers
// with sender and time (also after a change of the clock format), whose
// visible labels screen readers skip; an event line is read as it is.
func TestGTKMessageRowsHaveAName(t *testing.T) {
	needGTK(t)
	v, b := chatWindow(t)
	b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: "Hallo zusammen!"})
	b.Emit(bus.PermissionDenied{Reason: bus.DenyChannelFull})
	waitUntil(t, "the rows", func() bool { return len(v.channel.hist.items) >= 2 })
	onMain(func() {
		for _, r := range v.channel.hist.items {
			named := gtk.TestAccessibleHasProperty(r.row, gtk.AccessiblePropertyLabel)
			if message := r.sender != ""; named != message {
				t.Errorf("row %q (message %v): named %v", r.stamp.Text(), message, named)
			}
		}
		msg := v.channel.hist.items[0]
		if ok, got := a11ytest.LabelIs(msg.row, "anna, "+clock.Time(msg.at)); !ok {
			t.Errorf("message row: %s", got)
		}
		if !gtk.TestAccessibleHasRole(msg.stamp, gtk.AccessibleRolePresentation) {
			t.Error("the time label is read besides the row's name")
		}
		name := findWidget(msg.row, func(w gtk.Widgetter) bool {
			l, ok := coreglib.BaseObject(w).Cast().(*gtk.Label)
			return ok && l.Text() == "anna"
		})
		if name == nil || !gtk.TestAccessibleHasRole(name.(*gtk.Label), gtk.AccessibleRolePresentation) {
			t.Error("the sender label is read besides the row's name")
		}
		// The clock format changes (12/24 hours): the name follows.
		msg.stamp.SetText("x")
		msg.at = msg.at.Add(time.Hour)
		v.refreshTimes()
		if ok, got := a11ytest.LabelIs(msg.row, "anna, "+clock.Time(msg.at)); !ok {
			t.Errorf("after the clock refresh: %s", got)
		}
	})
}
