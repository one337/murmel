package admin

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The text area can get narrower than an image that is not shown is in it
// right now, so that the dialog fits into a window of 360 px.
func TestGTKDescriptionWithAStandInGetsNarrow(t *testing.T) {
	needGTK(t)
	var e *descEditor
	var win *gtk.Window
	onMain(func() {
		e = newDescEditor(`<p>a</p><img src="https://pictures.example.org/a.png"/><p>b</p>`, 0)
		win = gtk.NewWindow()
		win.SetDefaultSize(800, 500)
		win.SetChild(e.root)
		win.Present()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	least := 0
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		shown := false
		onMain(func() {
			shown = e.ed.View().Width() > 320 && e.preview.FirstChild() != nil
			least, _, _, _ = gtk.BaseWidget(e.ed.View().Parent()).Measure(gtk.OrientationHorizontal, -1)
		})
		if shown {
			break
		}
	}
	if least >= 320 {
		t.Errorf("the text area needs %d px, no less than the image", least)
	}
}
