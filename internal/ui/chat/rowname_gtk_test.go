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

// labelWithText is the label under w showing text (nil: none).
func labelWithText(w gtk.Widgetter, text string) *gtk.Label {
	f := findWidget(w, func(w gtk.Widgetter) bool {
		l, ok := coreglib.BaseObject(w).Cast().(*gtk.Label)
		return ok && l.Text() == text
	})
	if f == nil {
		return nil
	}
	return f.(*gtk.Label)
}

// TestGTKMessageRowsHaveAName: a message row is named for screen readers
// with sender and time (also after a change of the clock format), whose
// visible labels screen readers skip; an event line is read as it is. In
// both looks.
func TestGTKMessageRowsHaveAName(t *testing.T) {
	needGTK(t)
	for _, l := range []look{lookClassic, lookBubbles} {
		v, b := chatWindow(t)
		onMain(func() { v.setLook(l) })
		b.Emit(bus.TextMessage{Sender: 7, ChannelIDs: []uint32{4}, Message: "Hallo zusammen!"})
		b.Emit(bus.PermissionDenied{Reason: bus.DenyChannelFull})
		waitUntil(t, "the rows", func() bool { return len(v.channel.hist.items) >= 2 })
		onMain(func() {
			for _, r := range v.channel.hist.items {
				named := gtk.TestAccessibleHasProperty(r.row, gtk.AccessiblePropertyLabel)
				if message := r.st.kind == rowMessage; named != message {
					t.Errorf("look %d: row %q (message %v): named %v", l, r.st.content, message, named)
				}
			}
			msg := v.channel.hist.items[0]
			if ok, got := a11ytest.LabelIs(msg.row, "anna, "+clock.Time(msg.st.at)); !ok {
				t.Errorf("look %d: message row: %s", l, got)
			}
			stamp := labelWithText(msg.row, clock.Time(msg.st.at))
			if stamp == nil || !gtk.TestAccessibleHasRole(stamp, gtk.AccessibleRolePresentation) {
				t.Errorf("look %d: the time label is read besides the row's name", l)
			}
			name := labelWithText(msg.row, "anna")
			if name == nil || !gtk.TestAccessibleHasRole(name, gtk.AccessibleRolePresentation) {
				t.Errorf("look %d: the sender label is read besides the row's name", l)
			}
			// The clock format changes (12/24 hours): the name follows.
			msg.st.at = msg.st.at.Add(time.Hour)
			v.refreshTimes()
			if ok, got := a11ytest.LabelIs(msg.row, "anna, "+clock.Time(msg.st.at)); !ok {
				t.Errorf("look %d: after the clock refresh: %s", l, got)
			}
			if labelWithText(msg.row, clock.Time(msg.st.at)) == nil {
				t.Errorf("look %d: the shown time did not follow", l)
			}
		})
	}
}
