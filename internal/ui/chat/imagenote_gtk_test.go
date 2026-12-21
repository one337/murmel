package chat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/one337/murmel/internal/ui/atspitest"
)

const (
	scaledNote = "Image scaled down: 2400\u202f×\u202f1600 → 1500\u202f×\u202f1000"
	keysText   = "Enter sends. Shift+Enter starts a new line, or a new item in a list; press it twice to end the list. Alt+Enter starts a new line within a list item."
)

// pasteLargeImage pastes a 2400×1600 image file, which is scaled down.
func pasteLargeImage(t *testing.T, c *composer) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "large.png")
	if err := os.WriteFile(p, pngData(t, 2400, 1600), 0o600); err != nil {
		t.Fatal(err)
	}
	paste(c, uriList(p))
	waitAttached(t, c)
}

// imageNote is the note beside the attached image ("" when hidden).
func imageNote(c *composer) string {
	var s string
	onMain(func() {
		if c.imageNote.Visible() {
			s = c.imageNote.Text()
		}
	})
	return s
}

// The note beside the attached image says how it was changed, stays while
// the image is attached (also after the 5 s of the notes below the field)
// and goes with the image.
func TestGTKImageNoteStaysWhileTheImageIsAttached(t *testing.T) {
	needGTK(t)
	_, c := attachChat(t)
	pasteLargeImage(t, c)
	waitUntil(t, "the note beside the image", func() bool { return c.imageNote.Visible() })
	if got := imageNote(c); got != scaledNote {
		t.Fatalf("note %q, want %q", got, scaledNote)
	}
	time.Sleep(5500 * time.Millisecond)
	if got := imageNote(c); got != scaledNote {
		t.Fatalf("after 5.5 s the note is %q, want it still there", got)
	}
	onMain(func() { c.setImage("", nil) }) // the remove button's handler
	if got := imageNote(c); got != "" {
		t.Fatalf("note %q left after the image was removed", got)
	}
}

// The remove button and sending take the note away; an image that is
// sent as it is gets no note, also after one that had one.
func TestGTKImageNoteGoesWithTheImage(t *testing.T) {
	needGTK(t)
	_, c := attachChat(t)
	pasteLargeImage(t, c)
	waitUntil(t, "the note", func() bool { return c.imageNote.Visible() })
	paste(c, gdk.NewContentProviderForBytes("image/png", glib.NewBytes(pngData(t, 50, 20))))
	waitUntil(t, "the small image without a note", func() bool {
		return c.image != "" && strings.HasPrefix(c.image, "data:image/png") && !c.imageNote.Visible() && c.thumb.Paintable() != nil
	})
	pasteLargeImage(t, c)
	waitUntil(t, "the note again", func() bool { return c.imageNote.Visible() })
	onMain(func() {
		c.buffer.SetText("look")
		c.SetSend(func(string, string) {})
		c.Submit()
	})
	if got := imageNote(c); got != "" {
		t.Fatalf("note %q left after sending", got)
	}
}

// Screen readers get the note as part of the field's description, after
// the keys, as long as the image is attached; asked over AT-SPI.
func TestGTKImageNoteDescribesTheFieldOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKImageNoteDescribesTheFieldOverATSPI") {
		return
	}
	_, c := attachChat(t)
	root := atspitest.Root(t)
	field := func() (atspitest.Node, bool) {
		for _, n := range root.Find("", "Message") {
			if n.Showing() && n.Role() != "label" && n.Role() != "tool tip" {
				return n, true
			}
		}
		return atspitest.Node{}, false
	}
	waitDesc := func(want string) {
		t.Helper()
		got := ""
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if n, ok := field(); ok {
				if got = n.Description(); got == want {
					return
				}
			}
		}
		t.Fatalf("the message field is described as %q, want %q", got, want)
	}
	waitDesc(keysText)
	pasteLargeImage(t, c)
	waitDesc(keysText + "\n" + scaledNote)
	onMain(func() { c.setImage("", nil) })
	waitDesc(keysText)
}
