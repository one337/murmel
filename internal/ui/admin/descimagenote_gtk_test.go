package admin

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/atspitest"
	"github.com/one337/murmel/internal/ui/gsignaltest"
)

const descScaledNote = "Image scaled down: 2400\u202f×\u202f1600 → 1500\u202f×\u202f1000"

// imageFile writes a flat w×h PNG file.
func imageFile(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		for y := range h {
			img.Set(x, y, color.RGBA{10, 120, 200, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "image.png")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// answerImageDialog makes the file dialog choose path from now on.
func answerImageDialog(t *testing.T, path *string) {
	t.Helper()
	orig := openImage
	openImage = func(_ gtk.Widgetter, _ string, done func(*gio.File)) { done(gio.NewFileForPath(*path)) }
	t.Cleanup(func() { openImage = orig })
}

// buttonWithTooltip is the first button under w with this tooltip.
func buttonWithTooltip(w gtk.Widgetter, tip string) *gtk.Button {
	if b, ok := coreglib.BaseObject(w).Cast().(*gtk.Button); ok && b.TooltipText() == tip {
		return b
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if b := buttonWithTooltip(c, tip); b != nil {
			return b
		}
	}
	return nil
}

// descEditorWindow is a description editor in a window.
func descEditorWindow(t *testing.T) *descEditor {
	t.Helper()
	var e *descEditor
	var win *gtk.Window
	onMain(func() {
		e = newDescEditor("<p>Rules</p>", 0)
		win = gtk.NewWindow()
		win.SetDefaultSize(800, 600)
		win.SetChild(e.root)
		win.Present()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	return e
}

// insertImage clicks the toolbar's image button (the dialog answers).
func insertImage(t *testing.T, e *descEditor) {
	t.Helper()
	onMain(func() {
		b := buttonWithTooltip(e.root, "Insert image…")
		if b == nil {
			t.Error("no image button")
			return
		}
		b.Emit("clicked")
	})
}

// shownNote is the note below the banner hint ("" when hidden).
func shownNote(e *descEditor) string {
	var s string
	onMain(func() {
		if e.imageNote.Visible() {
			s = e.imageNote.Text()
		}
	})
	return s
}

// The note on how an inserted image was changed stands below the banner
// hint until the next image; an image inserted as it is clears it.
func TestGTKDescriptionImageNoteUntilTheNextImage(t *testing.T) {
	needGTK(t)
	large, small := imageFile(t, 2400, 1600), imageFile(t, 300, 200)
	path := large
	answerImageDialog(t, &path)
	e := descEditorWindow(t)
	insertImage(t, e)
	waitFor(t, "the note", func() bool { return e.imageNote.Visible() })
	if got := shownNote(e); got != descScaledNote {
		t.Fatalf("note %q, want %q", got, descScaledNote)
	}
	var below bool
	onMain(func() {
		// Its own line right below the line with the banner hint.
		foot := gtk.BaseWidget(e.imageNote).PrevSibling()
		below = foot != nil && gtk.BaseWidget(foot).FirstChild() != nil &&
			coreglib.BaseObject(gtk.BaseWidget(foot).FirstChild()).Cast().(*gtk.Label).Label() ==
				"An image at the very start that is at least 480 px wide is shown as a banner across the channel header."
	})
	if !below {
		t.Error("the note is not right below the banner hint")
	}
	time.Sleep(500 * time.Millisecond)
	if got := shownNote(e); got != descScaledNote {
		t.Fatalf("note %q went away", got)
	}
	path = small
	insertImage(t, e)
	waitFor(t, "the second image without a note", func() bool {
		n := 0
		for _, l := range e.ed.Lines() {
			if l.Image != nil {
				n++
			}
		}
		return n == 2 && !e.imageNote.Visible()
	})
}

// Screen readers get the note as the description of the text field, as
// long as it is shown; asked over AT-SPI.
func TestGTKDescriptionImageNoteDescribesTheFieldOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKDescriptionImageNoteDescribesTheFieldOverATSPI") {
		return
	}
	large, small := imageFile(t, 2400, 1600), imageFile(t, 300, 200)
	path := large
	answerImageDialog(t, &path)
	e := descEditorWindow(t)
	root := atspitest.Root(t)
	waitDesc := func(want string) {
		t.Helper()
		got := "(no text field)"
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			for _, n := range root.Find("text box", "") {
				if n.Showing() {
					if got = n.Description(); got == want {
						return
					}
				}
			}
		}
		t.Fatalf("the text field is described as %q, want %q", got, want)
	}
	waitDesc("")
	insertImage(t, e)
	waitDesc(descScaledNote)
	path = small
	insertImage(t, e)
	waitDesc("")
}

// The context menu inserts an image as the button does.
func TestGTKDescriptionImageFromTheMenu(t *testing.T) {
	needGTK(t)
	path := imageFile(t, 40, 30)
	answerImageDialog(t, &path)
	e := descEditorWindow(t)
	var entry *gtk.Widget
	onMain(func() {
		ctrls := e.ed.View().ObserveControllers()
		for i := uint(0); i < ctrls.NItems(); i++ {
			if k, ok := ctrls.Item(i).Cast().(*gtk.EventControllerKey); ok && k.PropagationPhase() == gtk.PhaseCapture &&
				gsignaltest.EmitKeyPressed(k, gdk.KEY_Menu, 0, 0) {
				break
			}
		}
		if entry = menuEntry(e.root, "Insert Image…"); entry != nil {
			entry.Emit("clicked")
		}
	})
	if entry == nil {
		t.Fatal("no entry for an image in the menu")
	}
	waitFor(t, "the image in the description", func() bool { return strings.Contains(e.HTML(), "<img ") })
}

// menuEntry is the entry with this text that a menu under w offers.
func menuEntry(w gtk.Widgetter, text string) *gtk.Widget {
	o := coreglib.BaseObject(w)
	if b := gtk.BaseWidget(w); o.TypeFromInstance().Name() == "GtkModelButton" && o.ObjectProperty("text") == text && b.Visible() && b.IsSensitive() {
		return b
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if e := menuEntry(c, text); e != nil {
			return e
		}
	}
	return nil
}
