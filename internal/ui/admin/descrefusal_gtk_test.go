package admin

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/atspitest"
)

const (
	descHugeRefusal  = "Image not inserted\nThe image is too large (10000\u202f×\u202f6000 pixels). Scale it down first, to 1600\u202f×\u202f1000 pixels max."
	descTooLargeFile = "Image not inserted\nThe file is too large (over 50 MB). Save the image smaller or as JPEG."
	descUnreadable   = "Image not inserted\nThe file may be damaged. Open the image in an image editor and save it as PNG."
)

// hugeImageFile writes a PNG file whose header says 10000×6000.
func hugeImageFile(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	head := buf.Bytes()[:33] // the signature and the header chunk
	binary.BigEndian.PutUint32(head[16:], 10000)
	binary.BigEndian.PutUint32(head[20:], 6000)
	binary.BigEndian.PutUint32(head[29:], crc32.ChecksumIEEE(head[12:29]))
	p := filepath.Join(t.TempDir(), "huge.png")
	if err := os.WriteFile(p, head, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// A refused image is reported in a row below the note on the last image,
// which stays, and not beside the banner hint; the next image inserted and
// the close button take it away.
func TestGTKDescriptionRefusedImageIsReported(t *testing.T) {
	needGTK(t)
	broken := filepath.Join(t.TempDir(), "broken.png")
	if err := os.WriteFile(broken, []byte("not really a picture"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := imageFile(t, 2400, 1600)
	answerImageDialog(t, &path)
	e := descEditorWindow(t)
	insertImage(t, e)
	waitFor(t, "the note", func() bool { return e.imageNote.Visible() })
	path = hugeImageFile(t)
	insertImage(t, e)
	waitFor(t, "the refusal", func() bool { return e.refusal.Text() == descHugeRefusal })
	onMain(func() {
		above := coreglib.BaseObject(e.refusal.Widget().PrevSibling()).Native()
		if !e.imageNote.Visible() || e.status.Text() != "" || above != coreglib.BaseObject(e.imageNote).Native() {
			t.Errorf("note shown %v, beside the hint %q, row right below the note %v", e.imageNote.Visible(), e.status.Text(),
				above == coreglib.BaseObject(e.imageNote).Native())
		}
	})
	path = imageFile(t, 300, 200)
	insertImage(t, e)
	waitFor(t, "the next image without a refusal", func() bool { return e.refusal.Text() == "" && !e.imageNote.Visible() })
	path = broken
	insertImage(t, e)
	waitFor(t, "the refusal of the broken file", func() bool { return e.refusal.Text() == descUnreadable })
	path = filepath.Join(t.TempDir(), "big.png")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, 50<<20+1); err != nil { // sparse: takes no space
		t.Fatal(err)
	}
	insertImage(t, e)
	waitFor(t, "the refusal of the file over 50 MB", func() bool { return e.refusal.Text() == descTooLargeFile })
	onMain(func() {
		// The text gets the focus, also when it was elsewhere before.
		for i := 0; i < 5 && (i == 0 || e.ed.View().HasFocus()); i++ {
			coreglib.BaseObject(e.root.Root()).Emit("move-focus", gtk.DirTabForward)
		}
		if e.ed.View().HasFocus() {
			t.Error("Tab did not leave the text")
		}
		buttonWithTooltip(e.refusal.Widget(), "Close").Activate()
	})
	waitFor(t, "the row closed, the focus in the text", func() bool {
		return !e.refusal.Widget().Visible() && e.ed.View().HasFocus()
	})
}

// Screen readers get the refusal as part of the text field's description,
// after the note on the last image, while it is shown.
func TestGTKDescriptionRefusalDescribesTheFieldOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKDescriptionRefusalDescribesTheFieldOverATSPI") {
		return
	}
	path := imageFile(t, 2400, 1600)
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
	insertImage(t, e)
	waitDesc(descScaledNote)
	path = hugeImageFile(t)
	insertImage(t, e)
	waitDesc(descScaledNote + "\n" + descHugeRefusal)
	onMain(func() { buttonWithTooltip(e.refusal.Widget(), "Close").Activate() })
	waitDesc(descScaledNote)
}
