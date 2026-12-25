package chat

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image/png"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/gsignaltest"
)

// testFiles writes files for the tests: two images, a PDF and a file
// without a name extension that is no image.
func testFiles(t *testing.T) (png1, png2, pdf, noext string) {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	return write("one.png", pngData(t, 40, 30)), write("two.png", pngData(t, 30, 40)),
		write("paper.pdf", []byte("%PDF-1.4\n%\n")), write("notes", []byte("just some words, no picture"))
}

func fileURI(p string) string { return "file://" + p }

// uriList is the clipboard as a file manager (Nautilus) fills it on Copy:
// its own list, the URIs, and the paths as text.
func uriList(paths ...string) *gdk.ContentProvider {
	uris, gnome := "", "copy"
	for _, p := range paths {
		uris += fileURI(p) + "\r\n"
		gnome += "\n" + fileURI(p)
	}
	return gdk.NewContentProviderUnion([]*gdk.ContentProvider{
		gdk.NewContentProviderForBytes("x-special/gnome-copied-files", glib.NewBytes([]byte(gnome))),
		gdk.NewContentProviderForBytes("text/uri-list", glib.NewBytes([]byte(uris))),
		gdk.NewContentProviderForBytes("text/plain;charset=utf-8", glib.NewBytes([]byte(strings.Join(paths, "\n")))),
	})
}

// paste fills the clipboard with p and pastes as the field's menu (and
// Ctrl+V) does.
func paste(c *composer, p *gdk.ContentProvider) {
	onMain(func() {
		c.view.Clipboard().SetContent(p)
		c.view.ActivateAction("clipboard.paste", nil)
	})
}

// fieldText is the text in the message field.
func fieldText(c *composer) string {
	var s string
	onMain(func() {
		s = c.buffer.Text(c.buffer.StartIter(), c.buffer.EndIter(), true)
	})
	return s
}

// waitNote waits until the slot under the field shows text.
func waitNote(t *testing.T, c *composer, text string) {
	t.Helper()
	shown, visible := "", false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		onMain(func() { shown, visible = c.counter.Text(), c.counter.Visible() })
		if visible && shown == text {
			return
		}
	}
	t.Fatalf("timed out waiting for the note %q: shown %v %q", text, visible, shown)
}

const (
	refusalHeading = "Image not attached"
	unreadable     = "The file may be damaged. Open the image in an image editor and save it as PNG."
)

// refusalText is why an image was not attached, as the row above the text
// says ("" when hidden).
func refusalText(c *composer) string {
	var s string
	onMain(func() { s = c.refusal.Text() })
	return strings.TrimPrefix(s, refusalHeading+"\n")
}

// waitRefusal waits until the row above the text says why.
func waitRefusal(t *testing.T, c *composer, why string) {
	t.Helper()
	waitUntil(t, "the refusal "+why, func() bool { return c.refusal.Text() == refusalHeading+"\n"+why })
}

// waitAttached waits until an image is attached and shown above the text.
func waitAttached(t *testing.T, c *composer) {
	t.Helper()
	waitUntil(t, "the attached image", func() bool { return c.image != "" && c.attachment.Visible() })
}

// attachedSize is the size of the attached image (a PNG) in pixels.
func attachedSize(t *testing.T, c *composer) (w, h int) {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(c.image, "data:image/png;base64,"))
	if err != nil {
		t.Error(err)
		return 0, 0
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Error(err)
	}
	return cfg.Width, cfg.Height
}

// attachChat is a chat window and the channel chat's message field.
func attachChat(t *testing.T) (*View, *composer) {
	t.Helper()
	v, _ := chatWindow(t)
	return v, v.channel.composer
}

// A file pasted from a file manager is attached as with the file dialog:
// shown above the text, not sent, no path in the text.
func TestGTKPastedImageFileIsAttached(t *testing.T) {
	needGTK(t)
	v, c := attachChat(t)
	png1, _, _, _ := testFiles(t)
	paste(c, uriList(png1))
	waitAttached(t, c)
	if s := fieldText(c); s != "" {
		t.Errorf("text in the field: %q", s)
	}
	onMain(func() {
		if n := len(v.channel.hist.items); n != 0 {
			t.Errorf("%d rows: the image was sent", n)
		}
	})
}

// Image data on the clipboard (a screenshot, "Copy Image") is attached.
func TestGTKPastedImageDataIsAttached(t *testing.T) {
	needGTK(t)
	_, c := attachChat(t)
	paste(c, gdk.NewContentProviderForBytes("image/png", glib.NewBytes(pngData(t, 50, 20))))
	waitAttached(t, c)
	if s := fieldText(c); s != "" {
		t.Errorf("text in the field: %q", s)
	}
}

// Text stays text, and so does a link copied in a browser (a URI that is
// no file on this computer); nothing is attached.
func TestGTKPastedTextStaysText(t *testing.T) {
	needGTK(t)
	_, c := attachChat(t)
	paste(c, gdk.NewContentProviderForBytes("text/plain;charset=utf-8", glib.NewBytes([]byte("hello"))))
	waitUntil(t, "the pasted text", func() bool { return c.buffer.CharCount() == 5 })
	link := "https://example.org/page"
	paste(c, gdk.NewContentProviderUnion([]*gdk.ContentProvider{
		gdk.NewContentProviderForBytes("text/uri-list", glib.NewBytes([]byte(link+"\r\n"))),
		gdk.NewContentProviderForBytes("text/plain;charset=utf-8", glib.NewBytes([]byte(link))),
	}))
	waitUntil(t, "the pasted link", func() bool { return c.buffer.CharCount() == 5+len(link) })
	if s := fieldText(c); s != "hello"+link {
		t.Errorf("field %q, want %q", s, "hello"+link)
	}
	onMain(func() {
		if c.image != "" || c.counter.Visible() {
			t.Errorf("attached %v, note %q", c.image != "", c.counter.Text())
		}
	})
}

// Cells copied in a spreadsheet are offered as a picture too: they are
// pasted as a table, without formatting as text. A picture copied in a
// browser comes with HTML and is attached.
func TestGTKPastedCellsAreATable(t *testing.T) {
	needGTK(t)
	offered := func(html string) *gdk.ContentProvider {
		return gdk.NewContentProviderUnion([]*gdk.ContentProvider{
			gdk.NewContentProviderForBytes("image/png", glib.NewBytes(pngData(t, 50, 20))),
			gdk.NewContentProviderForBytes("text/html", glib.NewBytes([]byte(html))),
			gdk.NewContentProviderForBytes("text/plain;charset=utf-8", glib.NewBytes([]byte("a\tb"))),
		})
	}
	const cells = `<table><tr><td bgcolor="#ffff00">a</td><td>b</td></tr></table>`
	_, c := attachChat(t)
	paste(c, offered(cells))
	waitUntil(t, "the table", func() bool { return strings.HasSuffix(c.ed.HTML(), "<tr><td>a</td><td>b</td></tr></table>") })
	onMain(func() {
		if c.image != "" || c.counter.Visible() {
			t.Errorf("attached %v, note %q", c.image != "", c.counter.Text())
		}
	})

	_, plain := attachChat(t)
	onMain(func() { plain.ed.SetFormatting(false) })
	paste(plain, offered(cells))
	waitUntil(t, "the text of the table", func() bool { return plain.buffer.CharCount() > 0 })
	if s := fieldText(plain); s != "a\tb" {
		t.Errorf("without formatting %q", s)
	}

	_, picture := attachChat(t)
	paste(picture, offered(`<img src="https://example.org/a.png">`))
	waitUntil(t, "the picture", func() bool { return picture.image != "" })
	if s := fieldText(picture); s != "" {
		t.Errorf("text in the field with the picture: %q", s)
	}
}

// A file that is no image gives a note and no path in the text: by its
// name (a PDF), or once it cannot be read as an image (no extension; the
// file dialog takes this path too).
func TestGTKPastedFileThatIsNoImage(t *testing.T) {
	needGTK(t)
	_, c := attachChat(t)
	_, _, pdf, noext := testFiles(t)
	for _, p := range []string{pdf, noext} {
		onMain(func() { c.refusal.Hide() })
		paste(c, uriList(p))
		waitRefusal(t, c, "Only images can be attached")
		onMain(func() {
			if c.image != "" || c.counter.Visible() {
				t.Errorf("%s: attached %v, note %v", filepath.Base(p), c.image != "", c.counter.Visible())
			}
		})
		if s := fieldText(c); s != "" {
			t.Errorf("%s: text in the field: %q", filepath.Base(p), s)
		}
	}
}

// Of several files the first image is attached, with a note.
func TestGTKPastedFilesAttachTheFirstImage(t *testing.T) {
	needGTK(t)
	_, c := attachChat(t)
	png1, png2, pdf, _ := testFiles(t)
	paste(c, uriList(pdf, png2, png1))
	waitAttached(t, c)
	waitNote(t, c, "Only the first image was attached")
	onMain(func() {
		if c.counter.HasCSSClass("error") {
			t.Error("the note is shown as an error")
		}
		if w, h := attachedSize(t, c); w != 30 || h != 40 {
			t.Errorf("a %d×%d image is attached, want the first one (30×40)", w, h)
		}
	})
}

// A server that takes no images: a note instead of an attachment.
func TestGTKPastedImageOnAServerWithoutImages(t *testing.T) {
	needGTK(t)
	for _, off := range []func(c *composer){
		func(c *composer) { c.SetImageLimit(0) },
		func(c *composer) { c.SetHTMLAllowed(false) },
	} {
		_, c := attachChat(t)
		png1, _, _, _ := testFiles(t)
		onMain(func() { off(c) })
		paste(c, uriList(png1))
		waitRefusal(t, c, "This server does not accept images")
		onMain(func() { c.refusal.Hide() })
		paste(c, gdk.NewContentProviderForBytes("image/png", glib.NewBytes(pngData(t, 50, 20))))
		waitRefusal(t, c, "This server does not accept images")
		onMain(func() {
			if c.image != "" {
				t.Error("an image was attached")
			}
		})
	}
}

// A locked field takes nothing.
func TestGTKPasteInALockedField(t *testing.T) {
	needGTK(t)
	_, c := attachChat(t)
	png1, _, _, _ := testFiles(t)
	onMain(func() { c.SetLocked("offline") })
	paste(c, uriList(png1))
	waitFrames(t, c.view, 3)
	onMain(func() {
		if c.image != "" || c.counter.Visible() {
			t.Errorf("attached %v, note %q", c.image != "", c.counter.Text())
		}
	})
}

// dropTargets are the drop targets for files on the message field and on
// the scrollback (capture phase, so that the text view does not insert a
// path).
func dropTargets(t *testing.T, conv *conversation) []*gtk.DropTarget {
	t.Helper()
	var out []*gtk.DropTarget
	onMain(func() {
		for _, w := range []gtk.Widgetter{conv.composer.frame, conv.scroll} {
			ctrls := gtk.BaseWidget(w).ObserveControllers()
			for i := uint(0); i < ctrls.NItems(); i++ {
				if d, ok := ctrls.Item(i).Cast().(*gtk.DropTarget); ok && d.PropagationPhase() == gtk.PhaseCapture {
					out = append(out, d)
				}
			}
		}
	})
	if len(out) != 2 {
		t.Fatalf("%d drop targets in the capture phase on the field and the scrollback, want 2", len(out))
	}
	return out
}

// The message field and the scrollback take dropped image data in the
// capture phase (before the text view).
func TestGTKDroppedImageDataTargets(t *testing.T) {
	needGTK(t)
	v, _ := attachChat(t)
	onMain(func() {
		for _, w := range []gtk.Widgetter{v.channel.composer.frame, v.channel.scroll} {
			n, files := 0, false
			ctrls := gtk.BaseWidget(w).ObserveControllers()
			for i := uint(0); i < ctrls.NItems(); i++ {
				switch d := ctrls.Item(i).Cast().(type) {
				case *gtk.DropTargetAsync:
					if d.PropagationPhase() == gtk.PhaseCapture {
						n++
					}
					// A link would be taken as a file before its image.
					if files {
						t.Errorf("%T: the target for files comes first", w)
					}
				case *gtk.DropTarget:
					files = true
				}
			}
			if !files {
				t.Errorf("%T: no target for files", w)
			}
			if n != 1 {
				t.Errorf("%T: %d targets for image data in the capture phase, want 1", w, n)
			}
		}
	})
}

// A drag is taken as image data whatever its format, also beside files or
// links, but not when it offers those or text beside a picture Murmel does
// not open. Data of no stated format is taken too.
func TestDragsTakenAsImageData(t *testing.T) {
	for _, c := range []struct {
		mimes []string
		want  bool
	}{
		{[]string{"image/png"}, true},
		{[]string{"image/tiff"}, true},
		{[]string{"image/x-wmf"}, true},
		{[]string{"image/png", "text/plain"}, true},
		{[]string{"image/tiff", "text/plain"}, false},
		{[]string{"image/png", "text/uri-list"}, true},
		{[]string{"image/tiff", "text/uri-list"}, false},
		{[]string{"text/uri-list", "text/plain"}, false},
		{[]string{"text/plain", "application/octet-stream"}, true},
		{[]string{"text/plain", `application/octet-stream;name="bild.png"`}, true},
		{[]string{"text/plain", "application/octet-stream-x"}, false},
		{[]string{"text/plain"}, false},
		{nil, false},
	} {
		if got := takesImageData(gdk.NewContentFormats(c.mimes)); got != c.want {
			t.Errorf("%q: %v, want %v", c.mimes, got, c.want)
		}
	}
}

// fakeDrop is a drag let go over the field that offers data as mimes; data
// nil: reading it fails.
type fakeDrop struct {
	mimes    []string
	data     []byte
	links    []string // the addresses in its list of files
	text     string
	read     []string // the types asked for
	finished []gdk.DragAction
}

func (d *fakeDrop) Formats() *gdk.ContentFormats { return gdk.NewContentFormats(d.mimes) }
func (d *fakeDrop) Finish(a gdk.DragAction)      { d.finished = append(d.finished, a) }
func (d *fakeDrop) ReadFiles(_ context.Context, done func([]*gio.File, error)) {
	var files []*gio.File
	for _, l := range d.links {
		files = append(files, gio.NewFileForURI(l))
	}
	glib.IdleAdd(func() {
		if files == nil {
			done(nil, errors.New("gone"))
			return
		}
		done(files, nil)
	})
}

func (d *fakeDrop) ReadText(_ context.Context, done func(string, error)) {
	glib.IdleAdd(func() { done(d.text, nil) })
}

func (d *fakeDrop) ReadAsync(_ context.Context, mimes []string, _ int, done gio.AsyncReadyCallback) {
	d.read = mimes
	glib.IdleAdd(func() { done(nil) })
}

func (d *fakeDrop) ReadFinish(gio.AsyncResulter) (string, gio.InputStreamer, error) {
	if d.data == nil {
		return "", nil, errors.New("gone")
	}
	return d.read[0], gio.NewMemoryInputStreamFromBytes(glib.NewBytes(d.data)), nil
}

// Dropped image data is attached; in a format Murmel does not open it is
// not even read, and the row says why, as when reading it fails.
func TestGTKDroppedImageData(t *testing.T) {
	needGTK(t)
	for _, test := range []struct {
		name string
		d    fakeDrop
		off  bool
		want string // the refusal, "" when attached
		read bool
	}{
		{"PNG", fakeDrop{mimes: []string{"image/tiff", "image/png"}, data: pngData(t, 30, 20)}, false, "", true},
		{"other format", fakeDrop{mimes: []string{"image/tiff"}, data: []byte("II*")}, false, unsupportedWhy, false},
		{"huge", fakeDrop{mimes: []string{"image/png"}, data: hugePNG(t)}, false, hugeWhy, true},
		{"unreadable", fakeDrop{mimes: []string{"image/png"}}, false, unreadable, true},
		{"no images here", fakeDrop{mimes: []string{"image/png"}, data: pngData(t, 30, 20)}, true, "This server does not accept images", false},
	} {
		_, c := attachChat(t)
		d := &test.d
		onMain(func() {
			if test.off {
				c.SetImageLimit(0)
			}
			if !c.onImageDrop(d) {
				t.Errorf("%s: the drop was not taken", test.name)
			}
		})
		if test.want == "" {
			waitAttached(t, c)
		} else {
			waitRefusal(t, c, test.want)
		}
		ended := gdk.DragAction(0)
		if test.read && d.data != nil {
			ended = gdk.ActionCopy
		}
		onMain(func() {
			if (len(d.read) > 0) != test.read || len(d.finished) != 1 || d.finished[0] != ended {
				t.Errorf("%s: read as %q, finished %v; want read %v, finished once with %v", test.name, d.read, d.finished, test.read, ended)
			}
			if test.want != "" && c.image != "" {
				t.Errorf("%s: attached", test.name)
			}
		})
	}
	_, c := attachChat(t)
	onMain(func() {
		c.SetLocked("offline")
		if d := (&fakeDrop{mimes: []string{"image/png"}}); c.onImageDrop(d) || len(d.finished) != 0 {
			t.Error("a locked field took the drop")
		}
	})
}

// What browsers offer when an image is dragged out of a page.
var (
	firefoxImage  = []string{"text/x-moz-url", "text/html", "text/plain", "image/png", "image/jpeg", "image/gif", "text/uri-list"}
	chromiumImage = []string{"text/x-moz-url", "text/html", "text/plain;charset=utf-8", "text/plain", `application/octet-stream;name="bild.png"`}
	chromiumX11   = []string{"text/x-moz-url", "text/plain", "application/octet-stream", "text/html"}
)

// An image dragged out of a browser is attached from the data offered with
// it. A file on this computer goes first, and the address is put in as
// text when there is no data to use.
func TestGTKDroppedBrowserImage(t *testing.T) {
	needGTK(t)
	const address = "https://example.org/bild"
	png30 := pngData(t, 30, 20)
	local, _, _, _ := testFiles(t)
	tiff := []byte("II*\x00\x08\x00\x00\x00")
	for _, test := range []struct {
		name  string
		d     fakeDrop
		off   bool
		width int    // of the attached image, 0 for none
		text  string // in the field
		why   string // the refusal
	}{
		{name: "Firefox", d: fakeDrop{mimes: firefoxImage, data: png30, links: []string{address}}, width: 30},
		{name: "Chromium", d: fakeDrop{mimes: chromiumImage, data: png30, text: address}, width: 30},
		{name: "Chromium on X11", d: fakeDrop{mimes: chromiumX11, data: png30, text: address}, width: 30},
		{name: "a local file first", d: fakeDrop{mimes: firefoxImage, data: png30, links: []string{address, fileURI(local)}}, width: localWidth(t, local)},
		{name: "unreadable files, image data", d: fakeDrop{mimes: firefoxImage, data: png30}, width: 30},
		{name: "unreadable data", d: fakeDrop{mimes: firefoxImage, links: []string{address}}, text: address},
		{name: "empty data", d: fakeDrop{mimes: firefoxImage, data: []byte{}, links: []string{address}}, text: address},
		{name: "unreadable file data", d: fakeDrop{mimes: chromiumImage, text: address}, text: address},
		{name: "a file that is no image", d: fakeDrop{mimes: chromiumImage, data: []byte("%PDF-1.7"), text: address}, text: address},
		{name: "no image and no address", d: fakeDrop{mimes: []string{"application/octet-stream"}, data: []byte("%PDF-1.7")}, why: "Only images can be attached"},
		{name: "unreadable data without address", d: fakeDrop{mimes: []string{"application/octet-stream"}}, why: unreadable},
		{name: "an image Murmel does not open", d: fakeDrop{mimes: chromiumImage, data: tiff, text: address}, why: unsupportedWhy},
		{name: "huge", d: fakeDrop{mimes: chromiumImage, data: hugePNG(t), text: address}, why: hugeWhy},
		{name: "no images here, Firefox", off: true, d: fakeDrop{mimes: firefoxImage, data: png30, links: []string{address}}, text: address},
		{name: "no images here, Chromium", off: true, d: fakeDrop{mimes: chromiumImage, data: png30, text: address}, text: address},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, c := attachChat(t)
			d := &test.d
			onMain(func() {
				if test.off {
					c.SetImageLimit(0)
				}
				if !takesImageData(d.Formats()) || !c.onImageDrop(d) {
					t.Error("the drop was not taken")
				}
			})
			switch {
			case test.width > 0:
				waitAttached(t, c)
			case test.why != "":
				waitRefusal(t, c, test.why)
			default:
				waitUntil(t, "the address", func() bool {
					return c.buffer.Text(c.buffer.StartIter(), c.buffer.EndIter(), true) == test.text
				})
			}
			waitUntil(t, "the end of the drop", func() bool { return len(d.finished) > 0 })
			onMain(func() {
				if test.width > 0 {
					if w, _ := attachedSize(t, c); w != test.width {
						t.Errorf("attached an image %d pixels wide, want %d", w, test.width)
					}
				} else if c.image != "" {
					t.Error("an image is attached")
				}
				if got := c.buffer.Text(c.buffer.StartIter(), c.buffer.EndIter(), true); got != test.text {
					t.Errorf("field %q, want %q", got, test.text)
				}
				want := gdk.ActionCopy
				if test.why != "" && d.data == nil || test.why == "Only images can be attached" {
					want = 0
				}
				if len(d.finished) != 1 || d.finished[0] != want {
					t.Errorf("finished %v, want once with %v", d.finished, want)
				}
			})
			if test.why == "" && refusalText(c) != "" {
				t.Errorf("refused: %q", refusalText(c))
			}
		})
	}
}

// localWidth is the width of the PNG file path.
func localWidth(t *testing.T, path string) int {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Width
}

// Files dropped on the message field or the scrollback take the same path
// as pasted ones.
func TestGTKDroppedFiles(t *testing.T) {
	needGTK(t)
	for i := range 2 {
		v, c := attachChat(t)
		target := dropTargets(t, v.channel)[i]
		png1, png2, pdf, _ := testFiles(t)
		var ok bool
		onMain(func() { ok = gsignaltest.EmitDropFiles(target, []string{fileURI(pdf)}) })
		waitRefusal(t, c, "Only images can be attached")
		onMain(func() { ok = ok && gsignaltest.EmitDropFiles(target, []string{fileURI(png1), fileURI(png2)}) })
		waitAttached(t, c)
		waitNote(t, c, "Only the first image was attached")
		if !ok {
			t.Errorf("target %d refused a drop", i)
		}
		if s := fieldText(c); s != "" {
			t.Errorf("target %d: text in the field: %q", i, s)
		}
	}
}

// A dropped link stays text; a locked field takes no drop.
func TestGTKDroppedLinksAndLock(t *testing.T) {
	needGTK(t)
	v, c := attachChat(t)
	target := dropTargets(t, v.channel)[0]
	onMain(func() { gsignaltest.EmitDropFiles(target, []string{"https://example.org/x"}) })
	if s := fieldText(c); s != "https://example.org/x" {
		t.Errorf("dropped link: field %q", s)
	}
	png1, _, _, _ := testFiles(t)
	onMain(func() {
		c.SetLocked("offline")
		if gsignaltest.EmitDropFiles(target, []string{fileURI(png1)}) {
			t.Error("a locked field took the drop")
		}
	})
}

// A note shown while an earlier one is still up stays its full 5 s: the
// earlier one's time does not end it.
func TestGTKANewerNoteKeepsItsTime(t *testing.T) {
	needGTK(t)
	_, c := attachChat(t)
	onMain(func() { c.showNote("earlier") })
	time.Sleep(3 * time.Second)
	onMain(func() { c.showNote("later") })
	time.Sleep(2500 * time.Millisecond) // the first note's 5 s are over
	onMain(func() {
		if !c.counter.Visible() || c.counter.Text() != "later" {
			t.Errorf("5.5 s after the first note, 2.5 s after the second: shown %v %q", c.counter.Visible(), c.counter.Text())
		}
	})
	waitUntil(t, "the second note gone", func() bool { return !c.counter.Visible() })
}

// A file that is an image by its name but cannot be decoded, and image data
// that cannot be decoded, say so; they are not called "no image".
func TestGTKPastedImageThatCannotBeRead(t *testing.T) {
	needGTK(t)
	_, c := attachChat(t)
	broken := filepath.Join(t.TempDir(), "kaputt.png")
	if err := os.WriteFile(broken, []byte("not really a picture"), 0o600); err != nil {
		t.Fatal(err)
	}
	paste(c, uriList(broken))
	waitRefusal(t, c, unreadable)
	onMain(func() { c.refusal.Hide() })
	paste(c, gdk.NewContentProviderForBytes("image/png", glib.NewBytes([]byte("not really a picture"))))
	waitRefusal(t, c, unreadable)
	onMain(func() {
		if c.image != "" {
			t.Error("attached")
		}
	})
}

// A file that cannot be read is refused without its path or the system's
// text; a long text wraps, and the window still fits 360 px.
func TestGTKUnreadableFileRefusalIsShortAndWraps(t *testing.T) {
	needGTK(t)
	v, _, _, win := lockWindow(t, 360, perms(textAllowed), perms(textAllowed))
	c := v.channel.composer
	missing := filepath.Join(t.TempDir(), strings.Repeat("a-very-long-folder-name/", 8), "picture.png")
	var log bytes.Buffer // written on the main loop only
	before := slog.Default()
	onMain(func() { slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil))) })
	paste(c, uriList(missing))
	waitRefusal(t, c, "The file can’t be read")
	onMain(func() { slog.SetDefault(before) })
	// The log tells what went wrong, but names no file either.
	if got := log.String(); !strings.Contains(got, "image not read") || strings.Contains(got, "picture") || strings.Contains(got, "folder-name") {
		t.Errorf("the log says %q", got)
	}
	// The longest text there is, to see it wrap.
	onMain(func() { c.refuse(hugeWhy) })
	why := func() *gtk.Label { return labelWithText(c.refusal.Widget(), hugeWhy) }
	waitUntil(t, "the text laid out", func() bool { return why() != nil && why().Width() > 0 })
	settleFrames()
	onMain(func() {
		minW, _, _, _ := gtk.BaseWidget(win).Measure(gtk.OrientationHorizontal, -1)
		if rowW := c.refusal.Widget().Width(); minW > 360 || win.Width() > 360 || rowW > win.Width() {
			t.Errorf("window needs %d px (now %d px), row %d px; want at most 360", minW, win.Width(), rowW)
		}
		if lines := why().Layout().LineCount(); lines < 2 {
			t.Errorf("the long text has %d line(s) at 360 px, want it wrapped", lines)
		}
	})
}

// An image that cannot be made small enough for the server's limit says
// so in a short sentence.
func TestGTKImageTooLargeForTheServer(t *testing.T) {
	needGTK(t)
	_, c := attachChat(t)
	onMain(func() { c.SetImageLimit(600) })
	paste(c, gdk.NewContentProviderForBytes("image/png", glib.NewBytes(pngData(t, 50, 20))))
	waitRefusal(t, c, "This image is too large for this server")
}
