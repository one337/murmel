package rowmenu

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
)

// The Menu key and Shift+F10 open a context menu; with other modifiers,
// or F10 alone, they do not.
func TestIsMenuKey(t *testing.T) {
	for _, c := range []struct {
		name   string
		keyval uint
		state  gdk.ModifierType
		want   bool
	}{
		{"Menu", gdk.KEY_Menu, 0, true},
		{"Shift+F10", gdk.KEY_F10, gdk.ShiftMask, true},
		{"Shift+F10 with Caps Lock", gdk.KEY_F10, gdk.ShiftMask | gdk.LockMask, true},
		{"F10", gdk.KEY_F10, 0, false},
		{"Ctrl+Shift+F10", gdk.KEY_F10, gdk.ShiftMask | gdk.ControlMask, false},
		{"Shift+Menu", gdk.KEY_Menu, gdk.ShiftMask, false},
		{"Ctrl+Menu", gdk.KEY_Menu, gdk.ControlMask, false},
	} {
		if got := IsMenuKey(c.keyval, c.state); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
