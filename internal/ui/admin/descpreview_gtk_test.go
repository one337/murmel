package admin

import (
	"strings"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// previewText is all label text in the preview.
func previewText(w gtk.Widgetter) string {
	var b strings.Builder
	if l, ok := coreglib.BaseObject(w).Cast().(*gtk.Label); ok {
		b.WriteString(l.Text())
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		b.WriteString(previewText(c))
	}
	return b.String()
}

// Opening the editor builds the preview once: loading the description is
// not an edit that builds it again. Typing still updates it.
func TestGTKDescriptionPreviewIsBuiltOnce(t *testing.T) {
	needGTK(t)
	var e *descEditor
	var win *gtk.Window
	var first gtk.Widgetter
	onMain(func() {
		e = newDescEditor("<p>Rules of the channel.</p>", 0)
		win = gtk.NewWindow()
		win.SetDefaultSize(600, 450)
		win.SetChild(e.root)
		win.Present()
		first = e.preview.FirstChild()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	if first == nil {
		t.Fatal("no preview after opening")
	}
	// Longer than the preview's delay: a second build would have happened.
	time.Sleep(time.Duration(previewDelayMs)*time.Millisecond + 300*time.Millisecond)
	onMain(func() {
		if now := e.preview.FirstChild(); now == nil || coreglib.BaseObject(now).Native() != coreglib.BaseObject(first).Native() {
			t.Error("the preview was built again after opening")
		}
	})
	onMain(func() { e.ed.Buffer().InsertAtCursor(" Be kind.") })
	waitFor(t, "the preview to show the typed text", func() bool {
		return strings.Contains(previewText(e.preview), "Be kind.")
	})
}
