package ui

import (
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The shortcuts window lists the keys of each part of the window; every
// one is a key GTK knows (an unknown one shows as nothing).
func TestGTKShortcutSections(t *testing.T) {
	needGTK(t)
	type key struct {
		val  uint
		mods gdk.ModifierType
	}
	got := map[string]map[key]string{}
	onMain(func() {
		for _, sec := range shortcutSections() {
			keys := map[key]string{}
			for _, s := range sec.items {
				if s.Title == "" || s.Accel == "" {
					t.Errorf("%s: an entry without text or keys: %+v", sec.title, s)
				}
				for a := range strings.FieldsSeq(s.Accel) {
					val, mods, ok := gtk.AcceleratorParse(a)
					if !ok || val == 0 {
						t.Errorf("%s: %s: %q is no key", sec.title, s.Title, a)
					}
					if other := keys[key{val, mods}]; other != "" {
						t.Errorf("%s: %s is both %q and %q", sec.title, a, other, s.Title)
					}
					keys[key{val, mods}] = s.Title
				}
			}
			got[sec.title] = keys
		}
	})
	for sec, want := range map[string][]key{
		"Channel List": {{gdk.KEY_Return, 0}, {gdk.KEY_space, 0}, {gdk.KEY_Right, 0}, {gdk.KEY_Left, 0},
			{gdk.KEY_Menu, 0}, {gdk.KEY_F10, gdk.ShiftMask}},
		"Moving a User": {{gdk.KEY_Up, 0}, {gdk.KEY_Down, 0}, {gdk.KEY_Home, 0}, {gdk.KEY_End, 0}, {gdk.KEY_Page_Up, 0},
			{gdk.KEY_Page_Down, 0}, {gdk.KEY_Right, 0}, {gdk.KEY_Left, 0}, {gdk.KEY_Return, 0}, {gdk.KEY_Escape, 0}},
		"Message List":  {{gdk.KEY_Up, 0}, {gdk.KEY_Down, 0}, {gdk.KEY_Return, 0}, {gdk.KEY_Escape, 0}},
		"Message Field": {{gdk.KEY_Return, 0}, {gdk.KEY_Return, gdk.ShiftMask}},
		"Editing Text": {{gdk.KEY_b, gdk.ControlMask}, {gdk.KEY_l, gdk.ControlMask | gdk.ShiftMask},
			{gdk.KEY_t, gdk.ControlMask | gdk.ShiftMask}, {gdk.KEY_Tab, 0}},
		"In a List": {{gdk.KEY_Tab, 0}, {gdk.KEY_Tab, gdk.ShiftMask}, {gdk.KEY_Return, gdk.AltMask}},
		"In a Table": {{gdk.KEY_Tab, 0}, {gdk.KEY_Tab, gdk.ShiftMask}, {gdk.KEY_Return, 0}, {gdk.KEY_Return, gdk.AltMask},
			{gdk.KEY_Escape, 0}},
		"Image View": {{gdk.KEY_s, gdk.ControlMask}},
	} {
		for _, k := range want {
			if got[sec][k] == "" {
				t.Errorf("%s: key %d with %v is missing", sec, k.val, k.mods)
			}
		}
	}
}
