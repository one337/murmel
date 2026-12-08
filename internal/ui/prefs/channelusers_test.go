package prefs

import (
	"testing"

	"github.com/one337/murmel/internal/settings"
)

// Choosing in the row changes the setting; the row starts at the stored
// value and offers the three choices in their order.
func TestGTKChannelUsersRow(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	onMain(func() {
		row := channelUsersRow(st)
		if got := row.Selected(); got != 2 {
			t.Errorf("starts at %d, want 2 (with sub-channels, the default)", got)
		}
		if n := row.Model().NItems(); n != 3 {
			t.Errorf("%d choices, want 3", n)
		}
		for i, want := range []string{"count", "channel", "subtree"} {
			row.SetSelected(uint(i))
			if got := st.ChannelUsers(); got != want {
				t.Errorf("choice %d stored as %q, want %q", i, got, want)
			}
		}
		st.SetChannelUsers("count")
		if got := channelUsersRow(st).Selected(); got != 0 {
			t.Errorf("a new row starts at %d for the stored count, want 0", got)
		}
	})
}
