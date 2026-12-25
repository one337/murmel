package richedit

import (
	"math"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

const formatted = `<p>a<span style="color:#ffff00;font-size:18pt"><u>yellow</u></span><s>gone</s></p><h1><span style="color:#0000ff">blue</span></h1><p>end</p>`

// A changed paragraph keeps its formatting. What is typed in formatted text
// or right behind it has the same, and undo and redo keep it all.
func TestGTKEditingKeepsTheFormat(t *testing.T) {
	needGTK(t)
	e := shown(t, formatted)
	at := func(offset int, text string) {
		onMain(func() {
			e.buffer.PlaceCursor(e.buffer.IterAtOffset(offset))
			typeText(e, text)
		})
		onMain(func() {}) // as between two keys
	}
	steps := []string{
		`<p>a<span style="color:#ffff00;font-size:18pt"><u>yelXlow</u></span><s>gone</s></p><h1><span style="color:#0000ff">blue</span></h1><p>end</p>`,
		`<p>a<span style="color:#ffff00;font-size:18pt"><u>yelXlow</u></span><s>goneY</s></p><h1><span style="color:#0000ff">blue</span></h1><p>end</p>`,
		`<p>a<span style="color:#ffff00;font-size:18pt"><u>yelXlow</u></span><s>goneY</s></p><h1><span style="color:#0000ff">blueZ</span></h1><p>end</p>`,
	}
	check := func(when, want string) {
		t.Helper()
		onMain(func() {
			if got := e.HTML(); got != want {
				t.Errorf("%s:\n got %s\nwant %s", when, got, want)
			}
		})
	}
	check("loaded", formatted)
	at(4, "X")
	check("typed in the middle", steps[0])
	at(12, "Y")
	check("typed at the end", steps[1])
	at(18, "Z")
	check("typed in the heading", steps[2])
	onMain(func() { e.Undo(); e.Undo() })
	check("undone", steps[0])
	onMain(func() { e.Undo() })
	check("all undone", formatted)
	onMain(func() { e.Redo(); e.Redo(); e.Redo() })
	check("done again", steps[2])
	// Bold is added to the rest.
	onMain(func() {
		e.buffer.SelectRange(e.buffer.IterAtOffset(1), e.buffer.IterAtOffset(3))
		e.BoldButton().SetActive(true)
		if got, want := e.HTML()[:120], `<p>a<span style="color:#ffff00;font-size:18pt"><b><u>ye</u></b></span><span style="color:#ffff00;font-size:18pt"><u>lXlo`; got != want {
			t.Errorf("bold: %s", got)
		}
		// A link has a colour of its own, a removed one does not bring the old back.
		e.SetLink("https://example.org/")
		if got, want := e.HTML()[:90], `<p>a<a href="https://example.org/"><span style="font-size:18pt"><b>ye</b></span></a><span s`; got[:len(want)-1] != want[:len(want)-1] {
			t.Errorf("link: %s", got)
		}
	})
}

// A word that is written over keeps its format, also between others, and
// only it changes; text pasted over it has its own.
func TestGTKReplacedTextKeepsItsFormat(t *testing.T) {
	needGTK(t)
	const words = `<p><u>one</u> <span style="color:#ff0000">red</span> <span style="font-size:18pt">big</span> plain <b>bold</b></p>`
	for _, c := range []struct {
		word, by, want string
	}{
		{"red", "x", `<span style="color:#ff0000">x</span>`},
		{"big", "xy", `<span style="font-size:18pt">xy</span>`},
		{"one", "x", "<u>x</u>"},
		{"plain", "x", "x"},
	} {
		e := shown(t, words)
		replace := func(text string) {
			from := strings.Index(bufferText(e), c.word)
			// With Shift+Ctrl+Left: the cursor is at the start.
			e.buffer.SelectRange(e.buffer.IterAtOffset(from), e.buffer.IterAtOffset(from+len(c.word)))
			// GTK does it like that when a key is typed.
			e.onKey(uint(text[0]), 0)
			e.buffer.DeleteSelection(true, true)
			e.buffer.InsertInteractiveAtCursor(text[:1], true)
			if len(text) > 1 {
				typeText(e, text[1:])
			}
		}
		old := map[string]string{"red": `<span style="color:#ff0000">red</span>`, "big": `<span style="font-size:18pt">big</span>`, "one": "<u>one</u>", "plain": "plain"}[c.word]
		onMain(func() {
			replace(c.by)
			if got, want := e.HTML(), strings.Replace(words, old, c.want, 1); got != want {
				t.Errorf("%s replaced:\n got %s\nwant %s", c.word, got, want)
			}
			e.Undo()
			if got := e.HTML(); got != words {
				t.Errorf("%s: after undo %s", c.word, got)
			}
			// Only deleted, what comes next is as the text before it.
			from := strings.Index(bufferText(e), "red")
			selectRange(e, from, from+3)
			e.buffer.BeginUserAction()
			e.buffer.DeleteSelection(true, true)
			e.buffer.EndUserAction()
			e.onKey('z', 0)
			typeText(e, "z")
			if got, want := e.HTML(), strings.Replace(words, ` <span style="color:#ff0000">red</span>`, " z", 1); got != want {
				t.Errorf("typed after deleting:\n got %s\nwant %s", got, want)
			}
		})
	}

	e := shown(t, words)
	onMain(func() {
		// Deleted, and the cursor put elsewhere.
		from := strings.Index(bufferText(e), "red")
		selectRange(e, from, from+3)
		e.buffer.DeleteSelection(true, true)
		cursorToEnd(e)
		e.buffer.InsertInteractiveAtCursor("z", true)
		if got := e.HTML(); !strings.HasSuffix(got, "<b>boldz</b></p>") {
			t.Errorf("typed elsewhere: %s", got)
		}
	})

	e = shown(t, words)
	onMain(func() {
		selectRange(e, 0, 3)
		e.view.Emit("copy-clipboard")
	})
	waitClipboard(t, e, "one")
	onMain(func() {
		from := strings.Index(bufferText(e), "red")
		selectRange(e, from, from+3)
		e.view.Emit("paste-clipboard")
	})
	waitText(t, e, "one one big plain bold")
	onMain(func() {
		if got, want := e.HTML(), strings.Replace(words, `<span style="color:#ff0000">red</span>`, "<u>one</u>", 1); got != want {
			t.Errorf("pasted:\n got %s\nwant %s", got, want)
		}
	})
}

// The only word of a line is written over: the line keeps the space around
// it that the client it is from wrote.
func TestGTKChangedLineKeepsItsMargins(t *testing.T) {
	needGTK(t)
	const html = `<p style="margin-top:0px">one</p><ul style="margin-top:0px"><li style="margin-top:12px">two</li><li>three</li></ul><p>end</p>`
	for _, word := range []string{"one", "two"} {
		e := shown(t, html)
		onMain(func() {
			from := len([]rune(bufferText(e)[:strings.Index(bufferText(e), word)]))
			selectRange(e, from, from+3)
			e.buffer.BeginUserAction()
			e.buffer.DeleteSelection(true, true)
			e.buffer.InsertInteractiveAtCursor("x", true)
			e.buffer.EndUserAction()
			if got, want := e.HTML(), strings.Replace(html, word, "x", 1); got != want {
				t.Errorf("%s:\n got %s\nwant %s", word, got, want)
			}
		})
	}
}

// A change of the style changes the colours on the screen, not the text.
func TestGTKStyleChangesOnlyTheShownColor(t *testing.T) {
	needGTK(t)
	sm := adw.StyleManagerGetDefault()
	display := gdk.DisplayGetDefault()
	onMain(func() {
		sheet := gtk.NewCSSProvider()
		sheet.LoadFromPath("../../../data/style.css")
		gtk.StyleContextAddProviderForDisplay(display, sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		t.Cleanup(func() { onMain(func() { gtk.StyleContextRemoveProviderForDisplay(display, sheet) }) })
	})
	e := shown(t, formatted)
	t.Cleanup(func() { onMain(func() { sm.SetColorScheme(adw.ColorSchemeDefault) }) })
	drawn := func() string {
		it := e.buffer.IterAtOffset(3)
		for _, tag := range it.Tags() {
			if tag.ObjectProperty("foreground-set").(bool) {
				return richColor(tag)
			}
		}
		return ""
	}
	onMain(func() { sm.SetColorScheme(adw.ColorSchemeForceLight) })
	waitOnMain(t, "a darker yellow", func() bool { c := drawn(); return c != "" && c != "#ffff00" })
	onMain(func() {
		if e.Changed() || e.HTML() != formatted {
			t.Errorf("light: the text is %s", e.HTML())
		}
		sm.SetColorScheme(adw.ColorSchemeForceDark)
	})
	waitOnMain(t, "yellow as sent", func() bool { return drawn() == "#ffff00" })
	onMain(func() {
		if e.Changed() || e.HTML() != formatted {
			t.Errorf("dark: the text is %s", e.HTML())
		}
	})
}

// Text has the size that it is shown with elsewhere, 80 to 150 %.
func TestGTKSizesInTheEditor(t *testing.T) {
	needGTK(t)
	onMain(func() {
		e := New(100)
		e.LoadHTML(`<p><span style="font-size:48pt">a</span></p><p><span style="font-size:1pt">b</span></p><h1><span style="font-size:12pt">c</span></h1>`)
		for line, want := range []float64{1.5, 0.8, 1.2} {
			it, _ := e.buffer.IterAtLine(line)
			got := 0.0
			for _, tag := range it.Tags() { // the last one wins
				if tag.ObjectProperty("scale-set").(bool) {
					got = tag.ObjectProperty("scale").(float64)
				}
			}
			if math.Abs(got-want) > 0.001 {
				t.Errorf("line %d: size %v, want %v", line, got, want)
			}
		}
	})
}

func richColor(tag *gtk.TextTag) string {
	c := tag.ObjectProperty("foreground-rgba").(interface {
		Red() float32
		Green() float32
		Blue() float32
	})
	const hex = "0123456789abcdef"
	s := "#"
	for _, v := range []float32{c.Red(), c.Green(), c.Blue()} {
		n := int(v*255 + 0.5)
		s += string(hex[n>>4]) + string(hex[n&15])
	}
	return s
}
