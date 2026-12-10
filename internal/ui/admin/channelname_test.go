package admin

import "testing"

// Saving without a name marks the name field; typing a name takes the
// mark away again.
func TestGTKChannelNameMarkGoesWhenTyping(t *testing.T) {
	needGTK(t)
	e, _ := editorOn(t, 640, PageGeneral)
	onMain(func() {
		e.name.SetText("")
		e.saveBtn.Emit("clicked")
		if !e.name.HasCSSClass("error") {
			t.Error("saving without a name does not mark the name field")
		}
		e.name.SetText("Lounge")
		if e.name.HasCSSClass("error") {
			t.Error("the mark stays after a name was typed")
		}
	})
}
