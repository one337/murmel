// Package standardname is the username Murmel fills in while the user has
// not chosen one, and how the fields for a username show it: greyed, and
// selected when the field gets the focus, so that typing replaces it.
package standardname

import (
	"strings"
	"unicode/utf8"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/weakref"
)

// Name is the username nobody has chosen.
const Name = "Murmel"

// Or returns name, or Name when name is empty.
func Or(name string) string {
	if name == "" {
		return Name
	}
	return name
}

// Attach makes row, a field for a username, show Name as described above.
// A name of the user's own is not selected when the field gets the focus.
// left runs when the focus has left the field (nil: nothing to do).
func Attach(row *adw.EntryRow, left func()) {
	ref := weakref.New(row)
	mark := func() {
		ref.Do(func(row *adw.EntryRow) {
			if strings.TrimSpace(row.Text()) == Name {
				row.AddCSSClass("standard-name")
			} else {
				row.RemoveCSSClass("standard-name")
			}
		})
	}
	row.ConnectChanged(mark)
	mark()

	focus := gtk.NewEventControllerFocus()
	focus.ConnectEnter(func() {
		// After GTK's own selection, and after the click that gave the
		// focus has put the cursor somewhere.
		glib.IdleAdd(func() { ref.Do(selectStandard) })
	})
	if left != nil {
		focus.ConnectLeave(left)
	}
	row.AddController(focus)
}

// selectStandard selects row's text if it is Name; GTK's selection of all
// of another one goes.
func selectStandard(row *adw.EntryRow) {
	text := row.Text()
	if strings.TrimSpace(text) == Name {
		row.SelectRegion(0, -1)
		return
	}
	if from, to, ok := row.SelectionBounds(); ok && to-from == utf8.RuneCountInString(text) {
		row.SetPosition(-1)
	}
}
