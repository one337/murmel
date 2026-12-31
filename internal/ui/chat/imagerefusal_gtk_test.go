package chat

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/atspitest"
)

const hugeWhy = "The image is too large (10000\u202f×\u202f6000 pixels). Scale it down first, to 1600\u202f×\u202f1000 pixels max."

// hugePNG says in its header that it is 10000×6000; it has no image data.
func hugePNG(t *testing.T) []byte {
	t.Helper()
	head := bytes.Clone(pngData(t, 1, 1)[:33])
	binary.BigEndian.PutUint32(head[16:], 10000)
	binary.BigEndian.PutUint32(head[20:], 6000)
	binary.BigEndian.PutUint32(head[29:], crc32.ChecksumIEEE(head[12:29]))
	return head
}

// refuseHuge lets the field refuse a 10000×6000 image file.
func refuseHuge(t *testing.T, c *composer) {
	t.Helper()
	onMain(func() { c.attachData(t.Context(), "huge.png", hugePNG(t), true, "") })
	waitRefusal(t, c, hugeWhy)
}

// closeRefusal is the row's close button.
func closeRefusal(c *composer) *gtk.Button {
	b, _ := findWidget(c.refusal.Widget(), func(w gtk.Widgetter) bool { _, ok := w.(*gtk.Button); return ok }).(*gtk.Button)
	return b
}

func pasteSmallImage(t *testing.T, c *composer) {
	t.Helper()
	paste(c, gdk.NewContentProviderForBytes("image/png", glib.NewBytes(pngData(t, 50, 20))))
}

// A refused image is reported in a row above the text, below an image
// attached before, which stays; the row does not go away by itself, and
// the text stays visible.
func TestGTKRefusedImageStaysReported(t *testing.T) {
	needGTK(t)
	for _, width := range []int{360, 1280} {
		v, _, _, win := lockWindow(t, width, perms(textAllowed), perms(textAllowed))
		c := v.channel.composer
		onMain(func() { c.buffer.SetText("look at this") })
		pasteSmallImage(t, c)
		waitAttached(t, c)
		refuseHuge(t, c)
		time.Sleep(5500 * time.Millisecond) // longer than the notes in the counter slot stay
		onMain(func() {
			if c.refusal.Text() != refusalHeading+"\n"+hugeWhy || c.image == "" || !c.attachment.Visible() || c.counter.Visible() {
				t.Errorf("%d px, after 5.5 s: row %q, attached %v, counter slot %v", width, c.refusal.Text(), c.image != "", c.counter.Visible())
			}
			_, _, _, imageBottom := spanIn(t, c.attachment, c.frame)
			_, _, rowTop, rowBottom := spanIn(t, c.refusal.Widget(), c.frame)
			_, _, textTop, textBottom := spanIn(t, c.view, c.frame)
			if rowTop < imageBottom || textTop < rowBottom || c.view.Height() < 20 || textBottom > c.frame.Height() {
				t.Errorf("%d px: image to %d, row %d–%d, text %d–%d of %d; want them below each other", width,
					imageBottom, rowTop, rowBottom, textTop, textBottom, c.frame.Height())
			}
			if win.Width() > width {
				t.Errorf("the window grew from %d to %d px", width, win.Width())
			}
		})
	}
}

// The close button takes the row away and leaves the text, the attached
// image and the focus in the text.
func TestGTKRefusalCloses(t *testing.T) {
	needGTK(t)
	v, _, _, win := lockWindow(t, 600, perms(textAllowed), perms(textAllowed))
	c := v.channel.composer
	onMain(func() { c.buffer.SetText("look at this") })
	pasteSmallImage(t, c)
	waitAttached(t, c)
	refuseHuge(t, c)
	waitUntil(t, "the row laid out", func() bool { return closeRefusal(c).Width() > 0 && focusOn(win, c.view) })
	settleFrames()
	onMain(func() {
		// The scrolled field around the text is a stop of its own.
		for i := 0; i < 2 && !focusOn(win, closeRefusal(c)); i++ {
			moveFocus(win, false)
		}
		if !focusOn(win, closeRefusal(c)) {
			t.Errorf("Shift+Tab in the text leads to %T, want the close button", win.Focus())
			return
		}
		closeRefusal(c).Activate()
	})
	waitUntil(t, "the row closed", func() bool { return c.refusal.Text() == "" && !c.refusal.Widget().Visible() })
	onMain(func() {
		if c.image == "" || !focusOn(win, c.view) {
			t.Errorf("attached %v, focus on %T", c.image != "", win.Focus())
		}
	})
	if s := fieldText(c); s != "look at this" {
		t.Errorf("text %q", s)
	}
	// Also with the focus elsewhere before, the text gets it.
	refuseHuge(t, c)
	onMain(func() {
		moveFocus(win, true)
		if focusOn(win, c.view) {
			t.Error("Tab did not leave the text")
		}
		closeRefusal(c).Activate()
	})
	waitUntil(t, "the row closed, the focus in the text", func() bool { return c.refusal.Text() == "" && focusOn(win, c.view) })
}

// Another image, attached, and sending take the row away; removing the
// image attached before does not.
func TestGTKRefusalGoesWithTheNextImageOrMessage(t *testing.T) {
	needGTK(t)
	_, c := attachChat(t)
	pasteSmallImage(t, c)
	waitAttached(t, c)
	refuseHuge(t, c)
	onMain(func() { removeButton(c).Activate() })
	waitUntil(t, "the image removed", func() bool { return c.image == "" })
	if got := refusalText(c); got != hugeWhy {
		t.Errorf("after removing the other image the row says %q", got)
	}
	pasteSmallImage(t, c)
	waitAttached(t, c)
	if got := refusalText(c); got != "" {
		t.Errorf("after another image the row still says %q", got)
	}
	refuseHuge(t, c)
	onMain(func() {
		c.SetSend(func(string, string) {})
		c.sendBtn.Emit("clicked")
	})
	if got := refusalText(c); got != "" {
		t.Errorf("after sending the row still says %q", got)
	}
}

// Screen readers hear a refusal once and get it as part of the field's
// description while it is shown; the close button has a name, and the picture
// beside the heading is not there for them.
func TestGTKRefusalDescribesTheFieldOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKRefusalDescribesTheFieldOverATSPI") {
		return
	}
	_, c := attachChat(t)
	root := atspitest.Root(t)
	waitDesc := func(want string) {
		t.Helper()
		got := ""
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			for _, n := range root.Find("text box", "Message") {
				if n.Showing() {
					if got = n.Description(); got == want {
						return
					}
				}
			}
		}
		t.Fatalf("the message field is described as %q, want %q", got, want)
	}
	// The test window's own title bar has a “Close” too.
	closeButtons := func() (n int) {
		for _, b := range root.Find("button", "Close") {
			if b.Showing() {
				n++
			}
		}
		return n
	}
	waitDesc(keysText)
	before := closeButtons()
	refuseHuge(t, c)
	waitDesc(keysText + "\n" + refusalHeading + "\n" + hugeWhy)
	if n := closeButtons(); n != before+1 {
		t.Errorf("%d buttons named “Close” with the row, %d without; want one more", n, before)
	}
	// The row is the parent of the texts' box: picture, texts, button.
	var row func(n atspitest.Node) []string
	row = func(n atspitest.Node) []string {
		for _, c := range n.Children() {
			for _, text := range c.Children() {
				if text.Name() != refusalHeading {
					continue
				}
				var roles []string
				for _, part := range n.Children() {
					roles = append(roles, part.Role())
				}
				return roles
			}
			if roles := row(c); roles != nil {
				return roles
			}
		}
		return nil
	}
	if got := row(root); len(got) != 2 || got[1] != "button" {
		t.Errorf("the row has %q for screen readers, want its texts and the button", got)
	}
	onMain(func() { closeRefusal(c).Activate() })
	waitDesc(keysText)
}

// An image file over 50 MB is refused before it is read, with what to do.
func TestGTKRefusedFileOver50MB(t *testing.T) {
	needGTK(t)
	_, c := attachChat(t)
	p := filepath.Join(t.TempDir(), "big.png")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(p, 50<<20+1); err != nil { // sparse: takes no space
		t.Fatal(err)
	}
	paste(c, uriList(p))
	waitRefusal(t, c, "The file is too large (over 50 MB). Save the image smaller or as JPEG.")
}

const unsupportedWhy = "Murmel can’t send this format. Open the image in an image editor and save it as PNG."

// content offers data as each of the MIME types mimes.
func content(data []byte, mimes ...string) *gdk.ContentProvider {
	var all []*gdk.ContentProvider
	for _, m := range mimes {
		all = append(all, gdk.NewContentProviderForBytes(m, glib.NewBytes(data)))
	}
	return gdk.NewContentProviderUnion(all)
}

// Image data only in formats Murmel does not open is refused without
// reading it; with text beside it, the text is pasted; with a PNG beside
// it, the PNG is taken.
func TestGTKPastedImageDataInOtherFormats(t *testing.T) {
	needGTK(t)
	_, c := attachChat(t)
	paste(c, content([]byte("anything"), "image/x-wmf", "image/tiff"))
	waitRefusal(t, c, unsupportedWhy)
	onMain(func() { c.refusal.Hide() })
	paste(c, gdk.NewContentProviderUnion([]*gdk.ContentProvider{
		content([]byte("anything"), "image/x-wmf"), content([]byte("a table"), "text/plain;charset=utf-8"),
	}))
	waitUntil(t, "the text", func() bool { return c.buffer.CharCount() == len("a table") })
	if got := refusalText(c); got != "" {
		t.Errorf("refused with %q beside the text", got)
	}
	paste(c, gdk.NewContentProviderUnion([]*gdk.ContentProvider{
		content([]byte("anything"), "image/tiff"), content(pngData(t, 30, 20), "image/png"),
	}))
	waitAttached(t, c)
	onMain(func() {
		if w, h := attachedSize(t, c); w != 30 || h != 20 {
			t.Errorf("attached %d×%d, want the PNG (30×20)", w, h)
		}
	})
}

// Pasted image data is checked before it is decoded, like a file: its size
// is told, though there is nothing to decode.
func TestGTKPastedHugeImageDataIsNotDecoded(t *testing.T) {
	needGTK(t)
	_, c := attachChat(t)
	paste(c, content(hugePNG(t), "image/png"))
	waitRefusal(t, c, hugeWhy)
}

// Files in other formats, by content or by name, are refused with what to
// do, whatever they are called.
func TestGTKPastedFileInAnotherFormat(t *testing.T) {
	needGTK(t)
	_, c := attachChat(t)
	for name, data := range map[string]string{
		"a.svg": `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`, "b.png": "\xd7\xcd\xc6\x9a....", "c.tga": "\x00\x00\x02....",
		"noextension": "/* XPM */",
	} {
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		onMain(func() { c.refusal.Hide() })
		paste(c, uriList(p))
		waitRefusal(t, c, unsupportedWhy)
	}
}
