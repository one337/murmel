package chat

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/gsignaltest"
	"github.com/one337/murmel/internal/ui/richedit"
)

// focusedText is the text view the focus is in: the field, or a cell of a
// table there.
func focusedText(t *testing.T, c *composer) *gtk.TextView {
	t.Helper()
	v, ok := c.root.Root().Focus().(*gtk.TextView)
	if !ok {
		t.Error("the focus is in no text")
		return gtk.NewTextView()
	}
	return v
}

// pressIn presses a key in v, first in its key controllers before the text.
func pressIn(v *gtk.TextView, keyval uint, state gdk.ModifierType) bool {
	ctrls := v.ObserveControllers()
	for i := uint(0); i < ctrls.NItems(); i++ {
		k, ok := ctrls.Item(i).Cast().(*gtk.EventControllerKey)
		if ok && k.PropagationPhase() == gtk.PhaseCapture && gsignaltest.EmitKeyPressed(k, keyval, 0, uint(state)) {
			return true
		}
	}
	return false
}

const tableStart = `<table border="1" cellspacing="0" cellpadding="4">`

// A table written in the message field is sent with the text around it.
// Enter goes down in it and never sends; below the table it does. The send
// button sends out of a cell.
func TestGTKMessageWithATable(t *testing.T) {
	needGTK(t)
	c, _, rec := editingField(t)
	onMain(func() {
		c.ed.Focus()
		typed(c, "My plan:")
		c.ed.TableButton().Emit("clicked")
		if c.sendBtn.Sensitive() != true {
			t.Error("the text beside an empty table cannot be sent")
		}
		for _, cell := range []string{"Day", "Time", "Game", "Monday", "20:00", "Chess"} {
			v := focusedText(t, c)
			v.Emit("insert-at-cursor", cell)
			pressIn(v, gdk.KEY_Tab, 0)
		}
		for range 5 {
			if !pressIn(focusedText(t, c), gdk.KEY_Return, 0) {
				t.Error("Enter in a cell reaches the message field")
			}
		}
		if len(rec.sent) != 0 {
			t.Errorf("sent from a cell: %q", rec.sent)
		}
		pressIn(focusedText(t, c), gdk.KEY_Escape, 0)
		typed(c, "All fine?")
		press(c, gdk.KEY_Return, 0)
	})
	table := tableStart + "<tr><th>Day</th><th>Time</th><th>Game</th></tr><tr><td>Monday</td><td>20:00</td><td>Chess</td></tr>" +
		"<tr><td></td><td></td><td></td></tr></table>"
	if want := "My plan:" + table + "All fine?"; len(rec.sent) != 1 || rec.sent[0] != want {
		t.Fatalf("sent %q\nwant %q", rec.sent, want)
	}
	onMain(func() {
		if c.view.Buffer().CharCount() != 0 || !c.view.IsFocus() {
			t.Error("the field is not empty and ready for the next message")
		}
		press(c, gdk.KEY_T, ctrlShift)
		if c.sendBtn.Sensitive() {
			t.Error("an empty table alone can be sent")
		}
		focusedText(t, c).Emit("insert-at-cursor", "x")
		if !c.sendBtn.Sensitive() {
			t.Error("a table alone cannot be sent")
		}
		c.sendBtn.Emit("clicked")
	})
	if want := tableStart + "<tr><th>x</th><th></th><th></th></tr><tr><td></td><td></td><td></td></tr><tr><td></td><td></td><td></td></tr></table>"; len(rec.sent) != 2 || rec.sent[1] != want {
		t.Errorf("sent %q\nwant %q", rec.sent, want)
	}
	onMain(func() {
		if c.view.Buffer().CharCount() != 0 || !c.view.IsFocus() {
			t.Error("sent from a cell, the field is not empty and ready for the next message")
		}
	})
}

// Coming back to the message field (F6, Escape in the messages) goes into
// the cell that was left; without formatting there is no table.
func TestGTKTableCellKeepsTheFocus(t *testing.T) {
	needGTK(t)
	c, _, _ := editingField(t)
	onMain(func() {
		c.SetButtons(allButtons(true))
		if !c.ed.TableButton().IsVisible() {
			t.Error("no button for a table")
		}
		c.ed.InsertTable()
		cell := focusedText(t, c)
		c.sendBtn.SetSensitive(true)
		c.sendBtn.GrabFocus()
		c.ed.Focus()
		if got := focusedText(t, c); !sameWidget(got, cell) || sameWidget(got, c.view) {
			t.Error("the focus does not go back into the cell")
		}
		c.SetHTMLAllowed(false)
		for _, b := range c.ed.FormatButtons() {
			if gtk.BaseWidget(b).IsVisible() {
				t.Errorf("%s is shown without formatting", gtk.BaseWidget(b).TooltipText())
			}
		}
		if c.ed.TableButton().IsVisible() || press(c, gdk.KEY_T, ctrlShift) && len(c.ed.Lines()) > 1 {
			t.Error("a table without formatting")
		}
	})
}

// With all its buttons and the length counter the toolbar fits a 360 px
// window.
func TestGTKMessageToolbarFitsANarrowWindow(t *testing.T) {
	needGTK(t)
	onMain(func() {
		sheet := gtk.NewCSSProvider()
		sheet.LoadFromPath("../../../data/style.css")
		gtk.StyleContextAddProviderForDisplay(gdk.DisplayGetDefault(), sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		t.Cleanup(func() { onMain(func() { gtk.StyleContextRemoveProviderForDisplay(gdk.DisplayGetDefault(), sheet) }) })
	})
	v, _, _, win := lockWindow(t, 360, perms(textAllowed), perms(textAllowed))
	c := v.channel.composer
	waitUntil(t, "the field to be editable", func() bool { return c.view.Editable() })
	onMain(func() {
		c.SetButtons(allButtons(true))
		c.SetImageLimit(1 << 20)
		c.counter.SetText("4999 / 5000")
		c.counter.SetVisible(true)
		if !c.ed.TableButton().IsVisible() || !c.imageBtn.IsVisible() {
			t.Error("not all buttons are shown")
		}
		for _, b := range c.ed.FormatButtons() {
			if w := gtk.BaseWidget(b); !w.IsVisible() || !w.IsAncestor(c.toolbar) {
				t.Errorf("%s is not shown", w.TooltipText())
			}
		}
		if _, w, _, _ := c.toolbar.Measure(gtk.OrientationHorizontal, -1); w > 360-2*8 { // the margins of the frame
			t.Errorf("the toolbar wants %d px", w)
		}
		if w, _, _, _ := win.Measure(gtk.OrientationHorizontal, -1); w > 360 {
			t.Errorf("the window needs %d px", w)
		}
	})
	// All of it lies in the window, with its margins.
	inside := func(w gtk.Widgetter) bool {
		b, ok := gtk.BaseWidget(w).ComputeBounds(win)
		return ok && b.Width() > 0 && b.X() >= 8 && b.X()+b.Width() <= 360-8
	}
	waitUntil(t, "the toolbar to fit", func() bool { return inside(c.toolbar) && inside(c.counter) && inside(c.sendBtn) })
}

func TestMessageTables(t *testing.T) {
	const table = "<table><tr><td>a</td><td>b c</td></tr><tr><td>1</td><td></td></tr></table>"
	const empty = "<table><tr><td></td><td></td></tr></table>"
	const pic = `<table><tr><td><img src="data:image/png;base64,AA=="/></td><td></td></tr></table>`
	text := func(s string) richedit.Line { return richedit.Line{Runs: []richedit.Run{{Text: s}}} }
	of := func(raw string) richedit.Line { return richedit.Line{Kind: richedit.FixedLine, Raw: raw} }
	for _, c := range []struct {
		name        string
		lines       []richedit.Line
		html, plain string
	}{
		{"alone", []richedit.Line{{}, of(table), {}}, table, "a\tb c\n1\t"},
		{"between text", []richedit.Line{text("x"), of(table), text("y"), text("z")}, "x" + table + "y<br/>z", "x\na\tb c\n1\t\ny\nz"},
		{"after an empty line", []richedit.Line{text("x"), {}, of(table)}, "x<br/>" + table, "x\n\na\tb c\n1\t"},
		{"two", []richedit.Line{of(table), of(table)}, table + table, "a\tb c\n1\t\na\tb c\n1\t"},
		{"an empty one", []richedit.Line{of(empty)}, "", ""},
		{"empty ones at the ends", []richedit.Line{of(empty), text("x"), of(empty)}, "x", "x"},
		{"only an image", []richedit.Line{of(pic)}, pic, richedit.PlainText([]richedit.Line{of(pic)})},
	} {
		lines := trimMessage(c.lines)
		if got := messageHTML(lines); got != c.html {
			t.Errorf("%s: %s, want %s", c.name, got, c.html)
		}
		if got := richedit.PlainText(lines); got != c.plain {
			t.Errorf("%s: text %q, want %q", c.name, got, c.plain)
		}
	}
}
