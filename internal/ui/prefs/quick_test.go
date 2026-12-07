package prefs

import (
	"testing"

	"github.com/one337/murmel/internal/settings"
)

// The list offers None, 1 to 10 and All; every value of the setting has
// its place, and every place its value.
func TestQuickConnectionChoices(t *testing.T) {
	for _, c := range []struct {
		n      int
		choice uint
	}{{0, 0}, {1, 1}, {3, 3}, {10, 10}, {settings.StartPageAll, 11}} {
		if got := quickChoice(c.n); got != c.choice {
			t.Errorf("value %d at place %d, want %d", c.n, got, c.choice)
		}
		if got := quickCount(c.choice); got != c.n {
			t.Errorf("place %d gives %d, want %d", c.choice, got, c.n)
		}
	}
}

// Choosing in the row changes the setting; the row starts at the stored
// value.
func TestGTKQuickConnectionsRow(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	onMain(func() {
		row := quickConnectionsRow(st)
		if got := row.Selected(); got != 3 {
			t.Errorf("starts at %d, want 3 (the default)", got)
		}
		row.SetSelected(11)
		if got := st.StartPageConnections(); got != settings.StartPageAll {
			t.Errorf("All stored as %d", got)
		}
		row.SetSelected(0)
		if got := st.StartPageConnections(); got != 0 {
			t.Errorf("None stored as %d", got)
		}
	})
}
