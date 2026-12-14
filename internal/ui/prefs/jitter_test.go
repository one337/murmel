package prefs

import (
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"

	"github.com/one337/murmel/internal/settings"
)

// The row offers 10 to 50 ms like the official client, starts at 10 and
// stores frames of 10 ms. A larger value from an older version shows as 50.
func TestGTKJitterRow(t *testing.T) {
	needGTK(t)
	onMain(func() {
		st := settings.NewMemory()
		row := jitterRow(st)
		if lower, upper := row.Adjustment().Lower(), row.Adjustment().Upper(); lower != 10 || upper != 50 {
			t.Errorf("offers %v to %v ms, want 10 to 50", lower, upper)
		}
		if got := row.Value(); got != 10 {
			t.Errorf("starts at %v ms, want 10", got)
		}
		row.SetValue(30)
		if got := st.JitterTargetFrames(); got != 3 {
			t.Errorf("30 ms stored as %d frames", got)
		}

		st.SetJitterTargetFrames(8)
		if got := jitterRow(st).Value(); got != 50 {
			t.Errorf("80 ms of an older version shown as %v ms, want 50", got)
		}
	})
}

// The heading says what the settings are about and does not repeat the
// title of the row below it.
func TestGTKReceptionGroup(t *testing.T) {
	needGTK(t)
	onMain(func() {
		group := receptionGroup(settings.NewMemory())
		if got := group.Title(); got != "Reception" {
			t.Errorf("heading %q", got)
		}
		row, ok := group.Row(0).(*adw.SpinRow)
		if !ok {
			t.Error("the first row is not the jitter buffer")
			return
		}
		if row.Title() == "" || row.Title() == group.Title() {
			t.Errorf("row %q under the heading %q", row.Title(), group.Title())
		}
	})
}
