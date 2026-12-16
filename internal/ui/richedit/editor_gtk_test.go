package richedit

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"reflect"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The GTK tests need a display. tools/verify.sh runs them under xvfb-run
// with MURMEL_GTK_TESTS=1 in a throwaway HOME; without it they are
// skipped, so a plain `go test` never opens a display.

var gtkReady bool

// GTK must run on the main thread: TestMain keeps it there and runs the
// GLib main loop while the tests run on other goroutines.
func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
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
func pngFile(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 48, 32))
	for x := range 48 {
		for y := range 32 {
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
		e.Load(Parse(html))
		box := gtk.NewBox(gtk.OrientationVertical, 0)
		box.Append(e.BoldButton())
		box.Append(e.ItalicButton())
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
		{Runs: []Run{{Text: "fett ", Bold: true}, {Text: "und "}, {Text: "beides", Bold: true, Italic: true, Link: "https://a.b/?x=1&y=2"}}},
		{Kind: ItemLine, Runs: []Run{{Text: "eins"}}},
		{Kind: ItemLine, Runs: []Run{{Text: "zwei ", Italic: true}, {Text: "drei"}}},
		{Runs: []Run{{Text: "Ende"}}},
	}
	e := shown(t, HTML(doc))
	wantLines(t, "read back", lines(t, e), doc)
	onMain(func() {
		if e.Changed() {
			t.Error("Changed after loading; want unchanged")
		}
	})
}

// Enter in a list starts the next item; Enter on an empty item ends the
// list (the empty line stays as a paragraph).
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
		typeText(e, "\n")
		typeText(e, "danach")
	})
	wantLines(t, "after Enter on the empty item", lines(t, e), []Line{
		{Kind: ItemLine, Runs: []Run{{Text: "eins"}}},
		{Kind: ItemLine, Runs: []Run{{Text: "zwei"}}},
		{},
		{Runs: []Run{{Text: "danach"}}},
	})
	onMain(func() {
		if !e.Changed() {
			t.Error("not Changed after typing")
		}
	})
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
		{Runs: []Run{{Text: "eins "}, {Text: "zwei", Italic: true}, {Text: " drei", Bold: true}}},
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

// The editor is freed once its owner drops it: the closures of its
// buffer, view and buttons hold it only weakly.
func TestGTKEditorIsFreed(t *testing.T) {
	needGTK(t)
	var ref weak.Pointer[Editor]
	var winFreed atomic.Bool
	onMain(func() {
		e := New(320)
		e.Load(Parse(`<h2>T</h2><ul><li>a</li></ul><p><a href="https://example.org">l</a></p>`))
		box := gtk.NewBox(gtk.OrientationVertical, 0)
		box.Append(e.BoldButton())
		box.Append(e.ItalicButton())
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
		if ref.Value() == nil && winFreed.Load() {
			return
		}
		if time.Since(start) >= 30*time.Second {
			t.Fatalf("after 30 s: editor still held %v, window freed %v", ref.Value() != nil, winFreed.Load())
		}
	}
}
