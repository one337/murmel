package prefs

import (
	"testing"

	"github.com/one337/murmel/internal/settings"
)

// Choosing in the row changes the chat-sender setting; the row starts at
// the stored value (avatar and name by default) and offers both choices in
// order.
func TestGTKChatSenderRow(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	onMain(func() {
		row := chatSenderRow(st)
		if got := row.Selected(); got != 0 {
			t.Errorf("starts at %d, want 0 (avatar and name, the default)", got)
		}
		if n := row.Model().NItems(); n != 2 {
			t.Errorf("%d choices, want 2", n)
		}
		for i, want := range []string{"avatar", "name"} {
			row.SetSelected(uint(i))
			if got := st.ChatSender(); got != want {
				t.Errorf("choice %d stored as %q, want %q", i, got, want)
			}
		}
		st.SetChatSender("name")
		if got := chatSenderRow(st).Selected(); got != 1 {
			t.Errorf("a new row starts at %d for the stored name only, want 1", got)
		}
	})
}
