package chat

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/clicktest"
	"github.com/one337/murmel/internal/ui/rendertest"
)

// After a message with a table is sent, the cursor is drawn in the empty
// field, and in a
// field that was locked with a cell open, once it is unlocked.
func TestGTKCursorIsDrawnAfterATable(t *testing.T) {
	needGTK(t)
	c, _, rec := editingField(t)
	onMain(func() { gtk.SettingsGetDefault().SetObjectProperty("gtk-cursor-blink", false) })
	t.Cleanup(func() { onMain(func() { gtk.SettingsGetDefault().ResetProperty("gtk-cursor-blink") }) })
	drawn := func() bool { return c.view.HasFocus() && rendertest.Cursor(c.view) }
	press := func(keys ...byte) {
		t.Helper()
		if err := clicktest.Press(keys...); err != nil {
			t.Fatal(err)
		}
	}
	table := func() {
		t.Helper()
		onMain(func() { c.view.GrabFocus() })
		waitUntil(t, "the cursor in the field", drawn)
		onMain(func() { c.ed.TableButton().Emit("clicked") })
		waitUntil(t, "the focus in a cell", func() bool {
			cell, ok := gtk.BaseWidget(c.view.Root().Focus()).Cast().(*gtk.TextView)
			return ok && cell.HasFocus() && !c.view.HasFocus()
		})
		press(clicktest.KeyA)
	}

	table()
	press(clicktest.KeyEscape)
	waitUntil(t, "the cursor below the table", drawn)
	press(clicktest.KeyReturn)
	waitUntil(t, "the message", func() bool { return rec.count() == 1 })
	waitUntil(t, "the cursor in the empty field", drawn)

	table()
	onMain(func() { c.SetLocked("no"); c.SetLocked("") })
	onMain(func() { c.view.GrabFocus() })
	waitUntil(t, "the cursor after a lock", drawn)

	press(clicktest.KeyReturn)
	waitUntil(t, "the second message", func() bool { return rec.count() == 2 })
	table()
	onMain(func() { c.SetLocked("no"); c.view.GrabFocus() })
	waitUntil(t, "the focus in the locked field", c.view.HasFocus)
	onMain(func() {
		if c.view.CursorVisible() || rendertest.Cursor(c.view) {
			t.Error("the locked field has a cursor")
		}
		c.SetLocked("")
	})
	waitUntil(t, "the cursor after the second lock", drawn)
}
