package richedit

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
)

// waitOnMain waits until f, run on the main thread, is true.
func waitOnMain(t *testing.T, what string, f func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		ok := false
		onMain(func() { ok = f() })
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: did not happen", what)
		}
	}
}

// Every description of the official client goes through the editor
// unchanged, byte for byte.
func TestGTKEditorSavesClientHTMLUnchanged(t *testing.T) {
	needGTK(t)
	for name, html := range clientHTML {
		e := shown(t, html)
		onMain(func() {
			if got := e.HTML(); got != html {
				t.Errorf("%s: saved as\n%s\nwant\n%s", name, got, html)
			}
			if e.Changed() {
				t.Errorf("%s: changed after loading", name)
			}
		})
	}
}

// What the user does in the editor: only the paragraphs it touches are
// written anew, and taking it back brings the loaded HTML back.
func TestGTKEditorKeepsUntouchedParagraphs(t *testing.T) {
	needGTK(t)
	const (
		red  = `<p style="font-family:Serif">Regel</p>`
		blue = `<p style="font-family:Sans">Regel</p>`
		list = `<ol><li><font face="Serif">eins</font></li><li><font face="Sans">zwei</font></li></ol>`
		all  = red + list + blue
	)
	// The text is "Regel", "1. eins", "2. zwei", "Regel".
	for _, tt := range []struct {
		name string
		do   func(e *Editor)
		want string
	}{
		{"typing at the end of a paragraph", func(e *Editor) {
			e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(5))
			typeText(e, "n")
		}, `<p>Regeln</p>` + list + blue},
		{"typing in the middle of a paragraph", func(e *Editor) {
			e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(2))
			typeText(e, "x")
		}, `<p>Rexgel</p>` + list + blue},
		{"typing and deleting it", func(e *Editor) {
			e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(5))
			typeText(e, "n")
			keyBackspace(e)
		}, all},
		{"bold", func(e *Editor) {
			selectRange(e, 0, 5)
			e.BoldButton().SetActive(true)
		}, `<p><b>Regel</b></p>` + list + blue},
		{"bold and off again", func(e *Editor) {
			selectRange(e, 0, 5)
			e.BoldButton().SetActive(true)
			e.BoldButton().SetActive(false)
		}, all},
		{"a link", func(e *Editor) {
			selectRange(e, 0, 5)
			e.SetLink("https://example.org/")
		}, `<p><a href="https://example.org/">Regel</a></p>` + list + blue},
		{"a heading", func(e *Editor) {
			selectRange(e, 0, 0)
			e.ToggleHeading()
		}, `<h2>Regel</h2>` + list + blue},
		{"Enter at the end of an item", func(e *Editor) {
			e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(13))
			typeText(e, "\n")
			typeText(e, "neu")
		}, red + `<ol><li><font face="Serif">eins</font></li><li>neu</li><li><font face="Sans">zwei</font></li></ol>` + blue},
		{"Enter within a paragraph", func(e *Editor) {
			e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(2))
			typeText(e, "\n")
		}, `<p>Re</p><p>gel</p>` + list + blue},
		{"two paragraphs joined", func(e *Editor) {
			e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(22))
			keyBackspace(e)
		}, red + `<ol><li><font face="Serif">eins</font></li><li>zweiRegel</li></ol>`},
		{"a line put together of two equal ones", func(e *Editor) {
			selectRange(e, 2, 24)
			e.Buffer().DeleteSelection(true, true)
		}, `<p>Regel</p>`},
		{"the first of two equal lines deleted", func(e *Editor) {
			selectRange(e, 0, 6)
			e.Buffer().DeleteSelection(true, true)
		}, list + blue},
		{"typed over with the same text", func(e *Editor) {
			selectRange(e, 0, 5)
			e.Buffer().DeleteSelection(true, true)
			typeText(e, "Regel")
		}, `<p>Regel</p>` + list + blue},
	} {
		e := shown(t, all)
		onMain(func() {
			if got := bufferText(e); got != "Regel\n1. eins\n2. zwei\nRegel" {
				t.Errorf("loaded as %q", got)
				return
			}
			tt.do(e)
			if got := e.HTML(); got != tt.want {
				t.Errorf("%s: saved as\n%s\nwant\n%s", tt.name, got, tt.want)
			}
			for e.Undo() { //nolint:revive // until there is nothing left
			}
			if got := e.HTML(); got != all || e.Changed() {
				t.Errorf("%s, taken back: saved as\n%s\nwant\n%s", tt.name, got, all)
			}
			for e.Redo() { //nolint:revive // until there is nothing left
			}
			if got := e.HTML(); got != tt.want {
				t.Errorf("%s, made again: saved as\n%s\nwant\n%s", tt.name, got, tt.want)
			}
		})
	}
}

// A paragraph cut and pasted elsewhere keeps its formatting; pasted as
// plain text it does not, and in another editor it is only what Murmel
// knows.
func TestGTKEditorMovesParagraphs(t *testing.T) {
	needGTK(t)
	const (
		red  = `<p style="font-family:Serif">Regel</p>`
		blue = `<p style="font-family:Sans">Regel</p>`
		mid  = `<p><font face="Serif">Mitte</font></p>`
	)
	e := shown(t, red+mid+blue)
	other := shown(t, `<p><font face="Serif">x</font></p>`)
	onMain(func() {
		selectRange(e, 0, 6) // with the end of its line
		keyCut(e)
		if got := e.HTML(); got != mid+blue {
			t.Errorf("cut: %s", got)
		}
		// Before the last line: "Mitte\n" is 6 characters.
		e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(6))
		e.view.Emit("paste-clipboard")
	})
	waitOnMain(t, "paste", func() bool { return bufferText(e) == "Mitte\nRegel\nRegel" })
	onMain(func() {
		if got := e.HTML(); got != mid+red+blue {
			t.Errorf("moved: saved as\n%s\nwant\n%s", got, mid+red+blue)
		}
		other.Buffer().PlaceCursor(other.Buffer().StartIter())
		other.view.Emit("paste-clipboard")
	})
	waitOnMain(t, "paste elsewhere", func() bool { return bufferText(other) == "Regel\nx" })
	onMain(func() {
		if got, want := other.HTML(), `<p>Regel</p><p><font face="Serif">x</font></p>`; got != want {
			t.Errorf("in another editor: saved as\n%s\nwant\n%s", got, want)
		}
		e.Buffer().PlaceCursor(e.Buffer().StartIter())
		pressKey(t, e, gdk.KEY_V, gdk.ControlMask|gdk.ShiftMask)
	})
	waitOnMain(t, "plain paste", func() bool { return bufferText(e) == "Regel\nMitte\nRegel\nRegel" })
	onMain(func() {
		if got, want := e.HTML(), `<p>Regel</p>`+mid+red+blue; got != want {
			t.Errorf("pasted as plain text: saved as\n%s\nwant\n%s", got, want)
		}
	})
}

// Text typed where two lines were joined is from neither of them, nor from
// a third.
func TestGTKEditorTextBetweenJoinedLinesIsNew(t *testing.T) {
	needGTK(t)
	e := shown(t, `<p style="font-family:Serif">Regel</p><p><font face="Serif">Mitte</font></p><p><font face="Serif">Ende</font></p>`)
	onMain(func() {
		del := func(from, to int) {
			selectRange(e, from, to)
			e.Buffer().DeleteSelection(true, true)
		}
		del(5, 12) // "RegelEnde"
		e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(5))
		typeText(e, "Regel")
		del(10, 14)
		del(0, 5)
		if got := bufferText(e); got != "Regel" {
			t.Fatalf("text %q", got)
		}
		if got, want := e.HTML(), `<p>Regel</p>`; got != want {
			t.Errorf("saved as %s, want %s", got, want)
		}
	})
}
