package prefs

import (
	"testing"

	"github.com/one337/murmel/internal/settings"
)

// Choosing in the row changes the chat-messages setting; the row starts at
// the stored value (bubbles by default) and offers both choices in order.
func TestGTKChatMessagesRow(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	onMain(func() {
		row := chatMessagesRow(st)
		if got := row.Selected(); got != 0 {
			t.Errorf("starts at %d, want 0 (bubbles, the default)", got)
		}
		if n := row.Model().NItems(); n != 2 {
			t.Errorf("%d choices, want 2", n)
		}
		for i, want := range []string{"bubbles", "classic"} {
			row.SetSelected(uint(i))
			if got := st.ChatMessages(); got != want {
				t.Errorf("choice %d stored as %q, want %q", i, got, want)
			}
		}
		st.SetChatMessages("classic")
		if got := chatMessagesRow(st).Selected(); got != 1 {
			t.Errorf("a new row starts at %d for the stored classic look, want 1", got)
		}
	})
}
