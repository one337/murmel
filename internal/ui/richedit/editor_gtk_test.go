package richedit

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/testguard"
	"github.com/one337/murmel/internal/ui/richtext"
)

// The GTK tests need a display. tools/verify.sh runs them under xvfb-run
// with MURMEL_GTK_TESTS=1 in a throwaway HOME; without it they are
// skipped, so a plain `go test` never opens a display.

var gtkReady bool

// GTK must run on the main thread: TestMain keeps it there and runs the
// GLib main loop while the tests run on other goroutines.
func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	testguard.Check()
	if os.Getenv("MURMEL_GTK_TESTS") == "" || !gtk.InitCheck() {
		os.Exit(m.Run())
	}
	adw.Init()
	gtkReady = true
	loop := glib.NewMainLoop(nil, false)
	code := 0
	go func() {
		code = m.Run()
		glib.IdleAdd(func() bool { loop.Quit(); return false })
	}()
	loop.Run()
	os.Exit(code)
}

// needGTK skips a test without GTK and a display, except in CI, where a
// GTK test that cannot run is a failure.
func needGTK(t *testing.T) {
	t.Helper()
	if gtkReady {
		return
	}
	if os.Getenv("CI") != "" {
		t.Fatal("GTK test cannot run in CI: GTK did not start (tools/verify.sh runs it under xvfb-run with MURMEL_GTK_TESTS=1)")
	}
	t.Skip("needs GTK and a display: run with MURMEL_GTK_TESTS=1 under xvfb-run (tools/verify.sh)")
}

func onMain(f func()) {
	done := make(chan struct{})
	glib.IdleAdd(func() bool { f(); close(done); return false })
	<-done
}

// pngFile is a small PNG file GTK can read.
func pngFile(t *testing.T) []byte { return pngSized(t, 48, 32) }

// pngSized is a PNG file of w×h pixels.
func pngSized(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		for y := range h {
			img.Set(x, y, color.RGBA{200, 120, 40, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// shown returns an editor loaded with html in a window.
func shown(t *testing.T, html string) *Editor {
	t.Helper()
	var e *Editor
	var win *gtk.Window
	onMain(func() {
		e = New(320)
		e.LoadHTML(html)
		box := gtk.NewBox(gtk.OrientationVertical, 0)
		for _, b := range e.FormatButtons() {
			box.Append(b)
		}
		box.Append(e.View())
		box.Append(e.Swatch())
		win = gtk.NewWindow()
		win.SetDefaultSize(400, 300)
		win.SetChild(box)
		win.Present()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	return e
}

// typeText enters text at the cursor as typing does (the view's
// insert-at-cursor keybinding signal).
func typeText(e *Editor, text string) {
	e.View().Emit("insert-at-cursor", text)
}

func cursorToEnd(e *Editor) {
	e.Buffer().PlaceCursor(e.Buffer().EndIter())
}

func lines(t *testing.T, e *Editor) []Line {
	t.Helper()
	var got []Line
	onMain(func() { got = e.Lines() })
	return got
}

func wantLines(t *testing.T, what string, got, want []Line) {
	t.Helper()
	// For the origins see TestGTKEditorKeepsUntouchedParagraphs.
	got, want = slices.Clone(got), slices.Clone(want)
	for _, lines := range [][]Line{got, want} {
		for i := range lines {
			lines[i].origin = 0
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %+v\nwant %+v", what, got, want)
	}
}

// Loading a document and reading it back gives the same HTML.
func TestGTKEditorLoadsAndWritesBack(t *testing.T) {
	needGTK(t)
	doc := []Line{
		{Kind: ImageLine, Image: pngFile(t)},
		{Kind: HeadingLine, Runs: []Run{{Text: "Titel"}}},
		{Runs: []Run{{Text: "fett ", Format: Format{Bold: true}}, {Text: "und "}, {Text: "beides", Link: "https://a.b/?x=1&y=2", Format: Format{Bold: true, Italic: true}}}},
		{Kind: ItemLine, Runs: []Run{{Text: "eins"}}},
		{Kind: ItemLine, Runs: []Run{{Text: "zwei ", Format: Format{Italic: true}}, {Text: "drei"}}},
		{Runs: []Run{{Text: "Ende"}}},
	}
	// Read from HTML, the image carries its attributes.
	in := HTML(doc)
	e := shown(t, in)
	wantLines(t, "read back", lines(t, e), Parse(in))
	if got := lines(t, e); len(got) > 0 {
		got[0].Attrs = nil
		wantLines(t, "read back without the image's attributes", got, doc)
	}
	onMain(func() {
		if e.Changed() {
			t.Error("Changed after loading; want unchanged")
		}
	})
}

// Enter in a list starts the next item; Enter on an empty item ends the
// list: the item itself becomes the next paragraph, without an empty line
// in between; as one step to undo.
func TestGTKEditorEnterInAList(t *testing.T) {
	needGTK(t)
	e := shown(t, "<ul><li>eins</li></ul>")
	onMain(func() {
		cursorToEnd(e)
		typeText(e, "\n")
		typeText(e, "zwei")
	})
	wantLines(t, "after Enter in the list", lines(t, e), []Line{
		{Kind: ItemLine, Runs: []Run{{Text: "eins"}}},
		{Kind: ItemLine, Runs: []Run{{Text: "zwei"}}},
	})
	onMain(func() {
		typeText(e, "\n")
		if got, want := bufferText(e), "• eins\n• zwei\n• "; got != want {
			t.Errorf("after one Enter: %q, want %q", got, want)
		}
		typeText(e, "\n")
		if got, want := bufferText(e), "• eins\n• zwei\n"; got != want {
			t.Errorf("after Enter on the empty item: %q, want %q", got, want)
		}
		e.Undo()
		if got, want := bufferText(e), "• eins\n• zwei\n• "; got != want {
			t.Errorf("after undo: %q, want %q", got, want)
		}
		e.Redo()
		typeText(e, "danach")
	})
	wantLines(t, "after Enter on the empty item", lines(t, e), []Line{
		{Kind: ItemLine, Runs: []Run{{Text: "eins"}}},
		{Kind: ItemLine, Runs: []Run{{Text: "zwei"}}},
		{Runs: []Run{{Text: "danach"}}},
	})
	onMain(func() {
		if !e.Changed() {
			t.Error("not Changed after typing")
		}
	})
}

// Enter on an empty item between others ends the list there: the items
// after it stay a list.
func TestGTKEditorEnterOnAnEmptyItemBetweenOthers(t *testing.T) {
	needGTK(t)
	e := shown(t, "<ul><li>eins</li><li>zwei</li></ul>")
	onMain(func() {
		e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(len([]rune("• eins"))))
		typeText(e, "\n")
		typeText(e, "\n")
		typeText(e, "Mitte")
	})
	wantLines(t, "after ending the list in the middle", lines(t, e), []Line{
		{Kind: ItemLine, Runs: []Run{{Text: "eins"}}},
		{Runs: []Run{{Text: "Mitte"}}},
		{Kind: ItemLine, Runs: []Run{{Text: "zwei"}}},
	})
}

// Text put in keeps its iterator: GTK's own handlers and whoever inserts
// several pieces go on with it, also where the editor adds a bullet.
// GTK warns about one that went stale.
func TestGTKEditorInsertKeepsTheIterator(t *testing.T) {
	needGTK(t)
	e := shown(t, "<ul><li>eins</li></ul>")
	warnings := catchWarnings(t)
	onMain(func() {
		b := e.Buffer()
		it := b.EndIter()
		b.BeginUserAction()
		for _, piece := range []string{"\n", "zwei", "\nd", "rei"} {
			b.Insert(it, piece)
		}
		b.EndUserAction()
		if !it.IsEnd() {
			t.Errorf("after the pieces the iterator is at %d of %d", it.Offset(), b.CharCount())
		}
		cursorToEnd(e)
		typeText(e, "\n")
		typeText(e, "\n")
	})
	wantLines(t, "after the pieces", lines(t, e), []Line{
		{Kind: ItemLine, Runs: []Run{{Text: "eins"}}},
		{Kind: ItemLine, Runs: []Run{{Text: "zwei"}}},
		{Kind: ItemLine, Runs: []Run{{Text: "drei"}}},
	})
	if w := warnings(); len(w) > 0 {
		t.Errorf("GTK warned: %q", w)
	}
}

// The heading and list commands switch the cursor's line, and back; the
// line after a heading is a paragraph.
func TestGTKEditorHeadingAndList(t *testing.T) {
	needGTK(t)
	e := shown(t, "")
	var notified int
	onMain(func() {
		e.OnChange(func() { notified++ })
		typeText(e, "Titel")
		notified = 0
		e.ToggleHeading()
		if notified == 0 {
			t.Error("no change reported for the heading")
		}
		typeText(e, "\n")
		typeText(e, "Text")
	})
	wantLines(t, "heading, then Enter", lines(t, e), []Line{
		{Kind: HeadingLine, Runs: []Run{{Text: "Titel"}}},
		{Runs: []Run{{Text: "Text"}}},
	})
	onMain(func() {
		e.ToggleList()
		e.Buffer().PlaceCursor(e.Buffer().StartIter())
		e.ToggleHeading()
	})
	wantLines(t, "heading off, list on", lines(t, e), []Line{
		{Runs: []Run{{Text: "Titel"}}},
		{Kind: ItemLine, Runs: []Run{{Text: "Text"}}},
	})
	onMain(func() {
		cursorToEnd(e)
		e.ToggleList()
	})
	wantLines(t, "list off", lines(t, e), []Line{
		{Runs: []Run{{Text: "Titel"}}},
		{Runs: []Run{{Text: "Text"}}},
	})
	// Enter inside a heading: the part after the cursor is a paragraph.
	onMain(func() {
		e.Buffer().PlaceCursor(e.Buffer().StartIter())
		e.ToggleHeading()
		e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(3))
		typeText(e, "\n")
	})
	wantLines(t, "Enter inside a heading", lines(t, e), []Line{
		{Kind: HeadingLine, Runs: []Run{{Text: "Tit"}}},
		{Runs: []Run{{Text: "el"}}},
		{Runs: []Run{{Text: "Text"}}},
	})
}

// Bold and italic apply to the selection, or to what is typed next; the
// buttons show the formatting at the cursor; Ctrl+B and Ctrl+I switch
// them.
func TestGTKEditorBoldAndItalic(t *testing.T) {
	needGTK(t)
	e := shown(t, "<p>eins zwei</p>")
	onMain(func() {
		b := e.Buffer()
		start := b.IterAtOffset(5)
		b.SelectRange(start, b.EndIter())
		e.ItalicButton().Emit("clicked")
		b.PlaceCursor(b.IterAtOffset(2))
		if e.ItalicButton().Active() {
			t.Error("italic button on inside plain text")
		}
		cursorToEnd(e)
		if !e.ItalicButton().Active() {
			t.Error("italic button off at the end of italic text")
		}
		e.ItalicButton().Emit("clicked")
		if !e.onKey(gdk.KEY_b, gdk.ControlMask) {
			t.Error("Ctrl+B not handled")
		}
		typeText(e, " drei")
	})
	wantLines(t, "italic selection, then bold typing", lines(t, e), []Line{
		{Runs: []Run{{Text: "eins "}, {Text: "zwei", Format: Format{Italic: true}}, {Text: " drei", Format: Format{Bold: true}}}},
	})
	onMain(func() {
		e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(2))
		if e.BoldButton().Active() || e.ItalicButton().Active() {
			t.Error("buttons on inside plain text")
		}
		if !e.onKey(gdk.KEY_i, gdk.ControlMask) || !e.ItalicButton().Active() {
			t.Error("Ctrl+I did not switch italic on")
		}
		if e.onKey(gdk.KEY_b, 0) {
			t.Error("b without Ctrl handled as a shortcut")
		}
	})
}

// Underlining works like bold and italic, on others' underlined text too.
func TestGTKUnderline(t *testing.T) {
	needGTK(t)
	e := shown(t, "<p>eins <u>zwei</u></p>")
	onMain(func() {
		btn := buttonNamed(e, "Underline (Ctrl+U)")
		if btn == nil {
			t.Error("no button")
			return
		}
		b := e.Buffer()
		cursorToEnd(e)
		if !btn.Active() {
			t.Error("the button is off in underlined text")
		}
		pressKey(t, e, gdk.KEY_u, gdk.ControlMask)
		if btn.Active() {
			t.Error("Ctrl+U did not switch it off")
		}
		typeText(e, " drei")
		b.SelectRange(b.IterAtOffset(0), b.IterAtOffset(4))
		btn.Emit("clicked")
		if e.onKey(gdk.KEY_U, gdk.ControlMask|gdk.ShiftMask) || !btn.Active() {
			t.Error("Ctrl+Shift+U is for input methods")
		}
		if got, want := e.HTML(), "<p><u>eins</u> <u>zwei</u> drei</p>"; got != want {
			t.Errorf("%s, want %s", got, want)
		}
		e.Undo()
		if got, want := e.HTML(), "<p>eins <u>zwei</u> drei</p>"; got != want {
			t.Errorf("undone: %s, want %s", got, want)
		}
		e.SetFormatting(false)
		on := btn.Active()
		if pressKey(t, e, gdk.KEY_u, gdk.ControlMask); btn.Active() != on {
			t.Error("Ctrl+U formats where no formatting is allowed")
		}
	})
}

// buttonNamed is the editor's format button with the tooltip.
func buttonNamed(e *Editor, tooltip string) *gtk.ToggleButton {
	for _, w := range e.FormatButtons() {
		if b, ok := w.(*gtk.ToggleButton); ok && b.TooltipText() == tooltip {
			return b
		}
	}
	return nil
}

// A link is set on the selection and removed again; without a selection
// nothing changes.
func TestGTKEditorLinks(t *testing.T) {
	needGTK(t)
	e := shown(t, "<p>siehe Regeln</p>")
	onMain(func() {
		if _, sel := e.SelectedLink(); sel {
			t.Error("selection reported without one")
		}
		e.SetLink("https://example.org/none")
		b := e.Buffer()
		b.SelectRange(b.IterAtOffset(6), b.EndIter())
		e.SetLink("https://example.org/regeln")
		if href, sel := e.SelectedLink(); !sel || href != "https://example.org/regeln" {
			t.Errorf("selected link %q (selection %v)", href, sel)
		}
	})
	wantLines(t, "link set", lines(t, e), []Line{
		{Runs: []Run{{Text: "siehe "}, {Text: "Regeln", Link: "https://example.org/regeln"}}},
	})
	onMain(func() { e.SetLink("") })
	wantLines(t, "link removed", lines(t, e), []Line{{Runs: []Run{{Text: "siehe Regeln"}}}})
}

// An image goes on its own line; data that is no image is refused.
func TestGTKEditorInsertsImages(t *testing.T) {
	needGTK(t)
	e := shown(t, "<p>vorher</p>")
	img := pngFile(t)
	onMain(func() {
		cursorToEnd(e)
		if e.InsertImageAtCursor([]byte("no image")) {
			t.Error("non-image data inserted")
		}
		if !e.InsertImageAtCursor(img) {
			t.Error("image not inserted")
		}
		typeText(e, "nachher")
	})
	wantLines(t, "image line", lines(t, e), []Line{
		{Runs: []Run{{Text: "vorher"}}},
		{Kind: ImageLine, Image: img},
		{Runs: []Run{{Text: "nachher"}}},
	})
}

// The editor and its view are freed once its owner drops it: the closures
// of its buffer, view and buttons hold it only weakly.
func TestGTKEditorIsFreed(t *testing.T) {
	needGTK(t)
	var ref weak.Pointer[Editor]
	var winFreed, viewFreed atomic.Bool
	onMain(func() {
		e := New(320)
		coreglib.WeakRefObject(e.View(), func() { viewFreed.Store(true) })
		e.Load(Parse(`<h2>T</h2><ul><li>a</li></ul><p><a href="https://example.org">l</a></p>`))
		box := gtk.NewBox(gtk.OrientationVertical, 0)
		for _, b := range e.FormatButtons() {
			box.Append(b)
		}
		box.Append(e.View())
		box.Append(e.Swatch())
		win := gtk.NewWindow()
		win.SetChild(box)
		win.Present()
		ref = weak.Make(e)
		coreglib.WeakRefObject(win, func() { winFreed.Store(true) })
		win.Destroy()
	})
	start := time.Now()
	for {
		runtime.GC()
		time.Sleep(20 * time.Millisecond)
		onMain(func() {})
		if ref.Value() == nil && winFreed.Load() && viewFreed.Load() {
			return
		}
		if time.Since(start) >= 30*time.Second {
			t.Fatalf("after 30 s: editor still held %v, window freed %v, view freed %v",
				ref.Value() != nil, winFreed.Load(), viewFreed.Load())
		}
	}
}

// placeholders are the stand-ins for images the editor cannot show.
func placeholders(w gtk.Widgetter) []*gtk.Box {
	var out []*gtk.Box
	if b, ok := coreglib.BaseObject(w).Cast().(*gtk.Box); ok && b.HasCSSClass("image-placeholder") {
		out = append(out, b)
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		out = append(out, placeholders(c)...)
	}
	return out
}

// imgTags are the <img> elements of html, as written.
func imgTags(html string) []string {
	var out []string
	for rest := html; ; {
		i := strings.Index(rest, "<img")
		if i < 0 {
			return out
		}
		j := strings.Index(rest[i:], "/>")
		out = append(out, rest[i:i+j+2])
		rest = rest[i+j+2:]
	}
}

// Images Murmel cannot show stay in the description unchanged, with all
// their attributes, when text around them is edited; the editor shows a
// placeholder for each, as wide as images in the editor and as high as the
// image would be shown.
func TestGTKEditorKeepsImagesItCannotShow(t *testing.T) {
	needGTK(t)
	web := `<img src="https://example.org/karte.png" alt="Karte" width="100" height="40"/>`
	webp := `<img src="data:image/webp;base64,UklGRhIAAABXRUJQVlA4" alt="Logo" class="logo"/>`
	big := `<img src="https://example.org/gross.png" width="1000" height="500"/>`
	in := "<p>Anfang</p>" + web + "<p>Mitte</p>" + webp + big + "<p>Ende</p>"
	want := imgTags(HTML(Parse(in)))
	if len(want) != 3 {
		t.Fatalf("written HTML has %d images: %v", len(want), want)
	}
	e := shown(t, in)
	onMain(func() {
		ph := placeholders(e.View())
		if len(ph) != 3 {
			t.Errorf("%d placeholders, want 3", len(ph))
			return
		}
		// As wide as images in the editor; as high as the image would be.
		for i, size := range [][2]int{{320, 40}, {320, 120}, {320, 160}} {
			if w, h := ph[i].SizeRequest(); w != size[0] || h != size[1] {
				t.Errorf("placeholder %d: size %d×%d, want %d×%d", i, w, h, size[0], size[1])
			}
		}
		b := e.Buffer()
		b.PlaceCursor(b.StartIter())
		typeText(e, "Neuer ")
		cursorToEnd(e)
		typeText(e, " und Schluss")
	})
	var out string
	onMain(func() { out = e.HTML() })
	if got := imgTags(out); !reflect.DeepEqual(got, want) {
		t.Errorf("images after editing the text:\n got %v\nwant %v", got, want)
	}
	if !strings.Contains(out, "<p>Neuer Anfang</p>") || !strings.Contains(out, "<p>Ende und Schluss</p>") {
		t.Errorf("text edits missing: %s", out)
	}
}

// A placeholder is deleted like a character; undoing that and deleting a
// shown image brings both back as they were, with no replacement
// character in their place.
func TestGTKEditorDeletesImagesWithoutTrace(t *testing.T) {
	needGTK(t)
	img := pngFile(t)
	in := HTML([]Line{{Runs: []Run{{Text: "a"}}}, {Kind: ImageLine, Image: img}, {Runs: []Run{{Text: "b"}}}}) +
		`<img src="https://example.org/x.png"/><p>c</p>`
	e := shown(t, in)
	onMain(func() {
		b := e.Buffer()
		for _, line := range []int{3, 1} { // the placeholder, then the image
			start, _ := b.IterAtLine(line)
			end := start.Copy()
			end.ForwardChar()
			b.BeginUserAction()
			b.DeleteInteractive(start, end, true)
			b.EndUserAction()
		}
	})
	onMain(func() {}) // the main loop turns, as between two key presses
	onMain(func() {
		e.Undo()
		e.Undo()
		if got := e.HTML(); got != HTML(Parse(in)) {
			t.Errorf("after undoing both deletions: %s; want %s", got, HTML(Parse(in)))
		}
		e.Redo()
		e.Redo()
		// A replacement character that comes as text (pasted from
		// elsewhere) is no image either.
		cursorToEnd(e)
		typeText(e, "d\uFFFCe")
	})
	var out string
	onMain(func() { out = e.HTML() })
	if !strings.Contains(out, "de") {
		t.Errorf("typed text missing: %s", out)
	}
	if strings.Contains(out, "<img") || strings.Contains(out, "￼") {
		t.Errorf("after deleting, undoing and redoing: %s; want no image and no replacement character", out)
	}
	if !strings.Contains(out, "a") || !strings.Contains(out, "c") {
		t.Errorf("text lost: %s", out)
	}
}

// The placeholder says why the image is not shown and what it is, also to
// screen readers.
func TestGTKPlaceholderText(t *testing.T) {
	needGTK(t)
	large := pngSized(t, 3000, 10)
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10"/></svg>`)
	cases := []struct {
		html, title, detail string
	}{
		{`<img src="https://example.org/a.png"/>`, "Murmel does not load images from the web.", "Image on the web · example.org · kept"},
		{`<img src="data:image/webp;base64,UklGRhIAAABXRUJQVlA4"/>`, "Murmel cannot show this image format.", "WebP · " + glib.FormatSize(15) + " · kept"},
		// GTK could read these two; Murmel does not show them (A5).
		{`<img src="data:image/svg+xml;base64,` + base64.StdEncoding.EncodeToString(svg) + `"/>`, "Murmel cannot show this image format.",
			"SVG · " + glib.FormatSize(uint64(len(svg))) + " · kept"},
		{`<img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(large) + `"/>`, "Murmel does not show images this large.",
			"3000 × 10 px · " + glib.FormatSize(uint64(len(large))) + " · kept"},
	}
	for _, c := range cases {
		e := shown(t, c.html)
		onMain(func() {
			ph := placeholders(e.View())
			if len(ph) != 1 {
				t.Errorf("%s: %d placeholders", c.html, len(ph))
				return
			}
			var texts []string
			for w := ph[0].FirstChild(); w != nil; w = gtk.BaseWidget(w).NextSibling() {
				if l, ok := w.(*gtk.Label); ok {
					texts = append(texts, l.Label())
				}
			}
			if !reflect.DeepEqual(texts, []string{c.title, c.detail}) {
				t.Errorf("texts %q, want %q and %q", texts, c.title, c.detail)
			}
			if ph[0].AccessibleRole() != gtk.AccessibleRoleImg {
				t.Errorf("role %v, want img", ph[0].AccessibleRole())
			}
		})
	}
}

// A placeholder is never wider than the text area: placed in a narrow
// editor it takes the width there, and it grows to the width of images when
// the editor gets wider.
func TestGTKPlaceholderFitsTheEditor(t *testing.T) {
	needGTK(t)
	var e *Editor
	var win *gtk.Window
	onMain(func() {
		e = New(320)
		e.View().SetLeftMargin(12)
		e.View().SetRightMargin(12)
		sc := gtk.NewScrolledWindow()
		sc.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
		sc.SetChild(e.View())
		win = gtk.NewWindow()
		win.SetDefaultSize(250, 400)
		win.SetChild(sc)
		win.Present()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	widths := func() (frame, area int) {
		onMain(func() {
			if ph := placeholders(e.View()); len(ph) == 1 {
				frame, _ = ph[0].SizeRequest()
			}
			area = e.View().Width() - 24
		})
		return frame, area
	}
	wait := func(what string, ok func(frame, area int) bool) {
		t.Helper()
		var frame, area int
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if frame, area = widths(); area > 0 && ok(frame, area) {
				return
			}
		}
		t.Fatalf("%s: placeholder %d px wide, text area %d px", what, frame, area)
	}
	wait("narrow editor shown", func(_, area int) bool { return area < 320 })
	onMain(func() { e.Load(Parse(`<p>a</p><img src="https://example.org/a.png"/><p>b</p>`)) })
	wait("placeholder in the narrow editor", func(frame, area int) bool { return area < 320 && frame == area })
	onMain(func() { win.SetDefaultSize(500, 400) })
	wait("wider editor", func(frame, area int) bool { return area > 320 && frame == 320 })
}

// Foreign heading levels survive editing: typing in an h1 or h3 keeps its
// level, undo and redo keep it, a heading set in the editor is h2, and
// turning a heading off makes a paragraph. Loading alone changes nothing.
func TestGTKEditorKeepsHeadingLevels(t *testing.T) {
	needGTK(t)
	in := "<h1>Eins</h1><h3>Drei</h3><p>Absatz</p>"
	e := shown(t, in)
	onMain(func() {
		if e.Changed() {
			t.Errorf("changed after loading: %s", e.HTML())
		}
		b := e.Buffer()
		end, _ := b.IterAtLine(0)
		end.ForwardToLineEnd()
		b.PlaceCursor(end)
		typeText(e, " plus")
	})
	onMain(func() {}) // the main loop turns, as between two key presses
	onMain(func() {
		b := e.Buffer()
		it, _ := b.IterAtLine(2)
		b.PlaceCursor(it)
		e.ToggleHeading() // the paragraph becomes a heading: h2
		it, _ = b.IterAtLine(1)
		b.PlaceCursor(it)
		e.ToggleHeading() // the h3 becomes a paragraph
	})
	want := "<h1>Eins plus</h1><p>Drei</p><h2>Absatz</h2>"
	onMain(func() {
		if got := e.HTML(); got != want {
			t.Errorf("after editing: %s\nwant %s", got, want)
		}
		e.Undo()
		if got := e.HTML(); got != "<h1>Eins plus</h1><h3>Drei</h3><h2>Absatz</h2>" {
			t.Errorf("after undoing the last step: %s (the h3 should be back)", got)
		}
		e.Redo()
		if got := e.HTML(); got != want {
			t.Errorf("after redo: %s\nwant %s", got, want)
		}
		// Turned on again, the former h3 is a heading Murmel sets: h2.
		b := e.Buffer()
		it, _ := b.IterAtLine(1)
		b.PlaceCursor(it)
		e.ToggleHeading()
		if got := e.HTML(); got != "<h1>Eins plus</h1><h2>Drei</h2><h2>Absatz</h2>" {
			t.Errorf("heading turned on again: %s, want it as h2", got)
		}
	})
}

// Turning a foreign heading off and on again, without undo between, gives
// a heading Murmel sets (h2): turning it off forgets the old level.
func TestGTKEditorHeadingOffForgetsTheLevel(t *testing.T) {
	needGTK(t)
	e := shown(t, "<h3>Drei</h3>")
	onMain(func() {
		e.Buffer().PlaceCursor(e.Buffer().StartIter())
		e.ToggleHeading()
		if got := e.HTML(); got != "<p>Drei</p>" {
			t.Errorf("heading turned off: %s, want <p>Drei</p>", got)
		}
		e.ToggleHeading()
		if got := e.HTML(); got != "<h2>Drei</h2>" {
			t.Errorf("heading turned on again: %s, want <h2>Drei</h2>", got)
		}
	})
}

// A change in one place leaves the rest of a description written
// elsewhere as it was: spaces next to a link stay outside it.
func TestGTKEditElsewhereKeepsForeignSpacing(t *testing.T) {
	needGTK(t)
	first := `<p>Regeln im <a href="https://example.org/w">Wiki</a> lesen.</p>`
	e := shown(t, first+`<p>Zweite Zeile</p>`)
	var got string
	onMain(func() {
		cursorToEnd(e)
		typeText(e, "!")
		got = e.HTML()
	})
	if want := first + `<p>Zweite Zeile!</p>`; got != want {
		t.Errorf("after an edit in the second line:\n got %s\nwant %s", got, want)
	}
}

// A heading is as large in the editor as where the text is shown.
func TestGTKHeadingsHaveTheSizeOfTheirLevel(t *testing.T) {
	needGTK(t)
	onMain(func() {
		e := New(100)
		e.LoadHTML("<h1>a</h1><h2>a</h2><h3>a</h3><h4>a</h4><h5>a</h5><h6>a</h6>")
		for l := 1; l <= 6; l++ {
			it, _ := e.buffer.IterAtLine(l - 1)
			scale := 0.0
			for _, tag := range it.Tags() { // the last one wins
				if tag.ObjectProperty("scale-set").(bool) {
					scale = tag.ObjectProperty("scale").(float64)
				}
			}
			if want := richtext.HeadingSize(l); scale != want {
				t.Errorf("h%d is shown at %v, want %v", l, scale, want)
			}
		}
	})
}
