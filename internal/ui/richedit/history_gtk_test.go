package richedit

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/gsignaltest"
)

// testClock is a clock the test moves by hand.
type testClock struct{ t time.Time }

func (c *testClock) now() time.Time       { return c.t }
func (c *testClock) pass(d time.Duration) { c.t = c.t.Add(d) }
func withClock(e *Editor) *testClock {
	c := &testClock{t: time.Unix(0, 0)}
	e.hist.now = c.now
	return c
}
func typeKeys(e *Editor, text string) {
	for _, r := range text {
		typeText(e, string(r))
	}
}
func selectRange(e *Editor, from, to int) {
	b := e.Buffer()
	b.SelectRange(b.IterAtOffset(from), b.IterAtOffset(to))
}
func bufferText(e *Editor) string { b := e.Buffer(); return b.Text(b.StartIter(), b.EndIter(), true) }

// pressKey presses a key in the editor as the keyboard does: through the
// view's key controllers that come before the view (capture phase). Main
// loop only: it reports with Errorf, never Fatal.
func pressKey(t *testing.T, e *Editor, keyval uint, state gdk.ModifierType) {
	t.Helper()
	ctrls := e.View().ObserveControllers()
	for i := uint(0); i < ctrls.NItems(); i++ {
		k, ok := ctrls.Item(i).Cast().(*gtk.EventControllerKey)
		if !ok || k.PropagationPhase() != gtk.PhaseCapture {
			continue
		}
		if gsignaltest.EmitKeyPressed(k, keyval, 0, uint(state)) {
			return
		}
	}
	t.Errorf("no key controller of the editor took key %d with %v before the view", keyval, state)
}

// Each command is one step: Ctrl+Z gives back exactly the text before it,
// Ctrl+Y (and Shift+Ctrl+Z) the text after it, with images and
// placeholders.
func TestGTKUndoTakesBackEachCommand(t *testing.T) {
	needGTK(t)
	img := pngFile(t)
	in := HTML([]Line{
		{Runs: []Run{{Text: "erste Zeile"}}},
		{Kind: ImageLine, Image: img},
		{Runs: []Run{{Text: "zweite Zeile"}}},
	}) + `<img src="https://example.org/x.png"/><p>Ende</p>`
	at := func(off int) func(e *Editor) {
		return func(e *Editor) { e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(off)) }
	}
	sel := func(from, to int) func(e *Editor) { return func(e *Editor) { selectRange(e, from, to) } }
	selLines := func(from, to int) func(e *Editor) {
		return func(e *Editor) {
			b := e.Buffer()
			start, _ := b.IterAtLine(from)
			end, _ := b.IterAtLine(to)
			b.SelectRange(start, end)
		}
	}
	commands := []struct {
		name  string
		where func(e *Editor) // the cursor or selection before the command
		do    func(e *Editor)
	}{
		{"bold on a selection", sel(0, 5), func(e *Editor) { e.BoldButton().Emit("clicked") }},
		{"italic by key", sel(6, 11), func(e *Editor) { pressKey(t, e, gdk.KEY_i, gdk.ControlMask) }},
		{"heading", at(2), func(e *Editor) { e.ToggleHeading() }},
		{"list", at(2), func(e *Editor) { e.ToggleList() }},
		{"link", sel(0, 5), func(e *Editor) { e.SetLink("https://example.org/") }},
		{"image", cursorToEnd, func(e *Editor) { e.InsertImageAtCursor(img) }},
		{"typed text", cursorToEnd, func(e *Editor) { typeKeys(e, "neu") }},
		{"pasted text", cursorToEnd, func(e *Editor) { typeText(e, "eingefügt") }},
		{"deleted image", at(0), func(e *Editor) { deleteLineStart(e, 1) }},
		{"deleted placeholder", at(0), func(e *Editor) { deleteLineStart(e, 3) }},
		{"cut selection with a placeholder", selLines(2, 4), func(e *Editor) { e.View().Emit("cut-clipboard") }},
	}
	for _, c := range commands {
		t.Run(c.name, func(t *testing.T) {
			e := shown(t, in)
			var before, after state
			var beforeHTML, afterHTML string
			var tags int
			onMain(func() {
				c.where(e)
				before, beforeHTML = e.state(), e.HTML()
				c.do(e)
				after, afterHTML = e.state(), e.HTML()
				tags = e.Buffer().TagTable().Size()
				if reflect.DeepEqual(before.lines, after.lines) {
					t.Error("the command changed nothing")
					return
				}
				pressKey(t, e, gdk.KEY_z, gdk.ControlMask)
				if got := e.state(); !reflect.DeepEqual(got.lines, before.lines) || e.HTML() != beforeHTML {
					t.Errorf("after Ctrl+Z:\n got %+v\nwant %+v", got.lines, before.lines)
				} else if got.insert != before.insert || got.bound != before.bound {
					t.Errorf("after Ctrl+Z the selection is %d–%d, want %d–%d as before", got.insert, got.bound, before.insert, before.bound)
				}
				if e.Changed() {
					t.Error("Changed after taking the change back")
				}
				pressKey(t, e, gdk.KEY_y, gdk.ControlMask)
				if got := e.state(); !reflect.DeepEqual(got.lines, after.lines) || e.HTML() != afterHTML {
					t.Errorf("after Ctrl+Y:\n got %+v\nwant %+v", got.lines, after.lines)
				}
				pressKey(t, e, gdk.KEY_z, gdk.ControlMask)
				pressKey(t, e, gdk.KEY_Z, gdk.ControlMask|gdk.ShiftMask)
				if got := e.state(); !reflect.DeepEqual(got.lines, after.lines) {
					t.Errorf("after Shift+Ctrl+Z:\n got %+v\nwant %+v", got.lines, after.lines)
				}
				if !e.Changed() {
					t.Error("not Changed with the change made again")
				}
				if n := e.Buffer().TagTable().Size(); n != tags {
					t.Errorf("%d text tags after undo and redo, want %d: the history leaves tags behind", n, tags)
				}
				if n := len(placeholders(e.View())); n != placeholdersIn(after) {
					t.Errorf("%d placeholders in the view, want %d", n, placeholdersIn(after))
				}
			})
		})
	}
}

// deleteLineStart deletes the first character of line as the Delete key
// does.
func deleteLineStart(e *Editor, line int) {
	b := e.Buffer()
	start, _ := b.IterAtLine(line)
	end := start.Copy()
	end.ForwardChar()
	b.BeginUserAction()
	b.DeleteInteractive(start, end, true)
	b.EndUserAction()
}

func placeholdersIn(s state) int {
	n := 0
	for _, l := range s.lines {
		if l.Kind == ImageLine && len(l.Attrs) > 0 && l.Image == nil {
			n++
		}
	}
	return n
}

// Typing is one step per word with the spaces after it; a pause of more
// than a second, moving the cursor and Backspace start a new step; a run
// of Backspace presses is one step.
func TestGTKUndoGroupsTyping(t *testing.T) {
	needGTK(t)
	e := shown(t, "")
	onMain(func() {
		clock := withClock(e)
		typeKeys(e, "eins zwei dr")
		clock.pass(2 * time.Second)
		typeKeys(e, "ei")
		e.Buffer().PlaceCursor(e.Buffer().StartIter())
		typeKeys(e, "null ")
		cursorToEnd(e)
		for range 2 {
			e.View().Emit("delete-from-cursor", gtk.DeleteChars, -1)
		}
		steps := []string{"null eins zwei dr", "null eins zwei drei", "eins zwei drei", "eins zwei dr", "eins zwei ", "eins ", ""}
		if got := bufferText(e); got != steps[0] {
			t.Errorf("text %q, want %q", got, steps[0])
			return
		}
		for _, want := range steps[1:] {
			e.Undo()
			if got := bufferText(e); got != want {
				t.Errorf("after an undo: %q, want %q", got, want)
			}
		}
		if e.CanUndo() {
			t.Error("more to undo than typed")
		}
		for i := len(steps) - 2; i >= 0; i-- {
			e.Redo()
			if got := bufferText(e); got != steps[i] {
				t.Errorf("after a redo: %q, want %q", got, steps[i])
			}
		}
	})
}

// Typing after the cursor went elsewhere is a step of its own, also when
// the cursor came back to where the typing ended.
func TestGTKUndoCursorMoveEndsTheStep(t *testing.T) {
	needGTK(t)
	e := shown(t, "")
	onMain(func() {
		withClock(e)
		typeKeys(e, "ab")
		e.Buffer().PlaceCursor(e.Buffer().StartIter())
		cursorToEnd(e)
		typeKeys(e, "c")
		e.Undo()
		if got := bufferText(e); got != "ab" {
			t.Errorf("after an undo: %q, want %q", got, "ab")
		}
	})
}

// Typing over a selection replaces it in one step.
func TestGTKUndoTypingOverASelection(t *testing.T) {
	needGTK(t)
	e := shown(t, "<p>Hallo Welt</p>")
	onMain(func() {
		withClock(e)
		selectRange(e, 6, 10)
		// As GTK commits a typed character: the selection goes first.
		b := e.Buffer()
		b.BeginUserAction()
		b.DeleteSelection(true, true)
		b.InsertInteractiveAtCursor("R", true)
		b.EndUserAction()
		typeKeys(e, "est")
		if got := bufferText(e); got != "Hallo Rest" {
			t.Errorf("after typing over the selection: %q, want %q", got, "Hallo Rest")
		}
		e.Undo()
		if got := bufferText(e); got != "Hallo Welt" {
			t.Errorf("after an undo: %q, want %q", got, "Hallo Welt")
		}
	})
}

// A new change after undoing drops what could be redone; Load starts the
// history afresh.
func TestGTKNewChangeClearsRedo(t *testing.T) {
	needGTK(t)
	e := shown(t, "<p>a</p>")
	onMain(func() {
		cursorToEnd(e)
		typeText(e, "bc")
		e.Undo()
		if !e.CanRedo() {
			t.Error("nothing to redo after an undo")
			return
		}
		typeText(e, "x")
		if e.CanRedo() || e.Redo() {
			t.Error("redo after a new change")
		}
		e.Load(Parse("<p>neu</p>"))
		if e.CanUndo() || e.CanRedo() {
			t.Error("history kept across Load")
		}
		if e.Changed() {
			t.Error("Changed right after Load")
		}
	})
}

// The history keeps 100 steps and 2 MB of text; the oldest go first. The
// states share an image's data instead of copying it.
func TestGTKHistoryLimits(t *testing.T) {
	needGTK(t)
	img := pngFile(t)
	e := shown(t, HTML([]Line{{Kind: ImageLine, Image: img}}))
	onMain(func() {
		cursorToEnd(e)
		for i := range historySteps + 1 {
			typeText(e, string(rune('a'+i%26))+"\n")
		}
		if n := len(e.hist.undo); n != historySteps {
			t.Errorf("%d steps kept, want %d", n, historySteps)
		}
		if first := e.hist.undo[0]; len(first.lines) < 2 {
			t.Errorf("oldest step kept %d lines; want the one after the first typing", len(first.lines))
		}
		// The same data: the same first byte in memory.
		data := &e.hist.undo[0].lines[0].Image[0]
		for i, s := range e.hist.undo {
			if s.lines[0].Kind != ImageLine || len(s.lines[0].Image) == 0 || &s.lines[0].Image[0] != data {
				t.Errorf("step %d holds a copy of the image", i)
				break
			}
		}

		e.Load(Parse("<p>x</p>"))
		cursorToEnd(e)
		// Each step keeps the whole text: with chunks of a twentieth of
		// the limit, the states before the 9th and 10th chunk (8 and 9
		// chunks) fit, one more would not.
		chunk := historyText / 20
		big := strings.Repeat("x", chunk)
		for range 10 {
			typeText(e, big)
		}
		total := 0
		var sizes []int
		for _, s := range e.hist.undo {
			total += s.size
			sizes = append(sizes, s.size)
		}
		if total > historyText {
			t.Errorf("%d characters kept, want at most %d", total, historyText)
		}
		if want := []int{8*chunk + 1, 9*chunk + 1}; !reflect.DeepEqual(sizes, want) {
			t.Errorf("kept steps of %v characters, want the newest two, %v", sizes, want)
		}
	})
}

// GTK's own history is off: only the editor's history takes changes back.
func TestGTKEditorHasNoGTKHistory(t *testing.T) {
	needGTK(t)
	e := shown(t, "<p>a</p>")
	onMain(func() {
		if e.Buffer().EnableUndo() {
			t.Error("GTK's history is on")
		}
	})
}

func waitText(t *testing.T, e *Editor, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		var got string
		onMain(func() { got = bufferText(e) })
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("text %q, want %q", got, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitClipboard(t *testing.T, e *Editor, want string) {
	t.Helper()
	got := make(chan string, 1)
	onMain(func() {
		e.View().Clipboard().ReadTextAsync(context.Background(), func(res gio.AsyncResulter) {
			s, _ := e.View().Clipboard().ReadTextFinish(res)
			got <- s
		})
	})
	select {
	case s := <-got:
		if s != want {
			t.Errorf("clipboard %q, want %q", s, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the clipboard did not answer")
	}
}

// A paste is one step, also of formatted text that GTK puts in piece by
// piece and in place of a selection; text copied before an undo keeps its
// links when pasted after it.
func TestGTKUndoPasteIsOneStep(t *testing.T) {
	needGTK(t)
	in := `<p><b>fett</b> <a href="https://example.org/">link</a></p>`
	e := shown(t, in)
	link := "https://example.org/"
	onMain(func() {
		withClock(e)
		selectRange(e, 0, 9)
		e.View().Emit("copy-clipboard")
	})
	waitClipboard(t, e, "fett link")
	paste := func(from, to int, want string) {
		t.Helper()
		onMain(func() {
			selectRange(e, from, to)
			e.View().Emit("paste-clipboard")
		})
		waitText(t, e, want)
	}
	pasted := []Line{{Runs: []Run{
		{Text: "fett", Format: Format{Bold: true}}, {Text: " "}, {Text: "link", Link: link}, {Text: "fett", Format: Format{Bold: true}}, {Text: " "}, {Text: "link", Link: link},
	}}}
	paste(9, 9, "fett linkfett link")
	wantLines(t, "after pasting", lines(t, e), pasted)
	onMain(func() { e.Undo() })
	wantLines(t, "after one undo", lines(t, e), Parse(in))
	onMain(func() { e.Redo() })
	wantLines(t, "after redo", lines(t, e), pasted)
	paste(0, 9, "fett linkfett link")
	onMain(func() { e.Undo() })
	wantLines(t, "after undoing a paste over a selection", lines(t, e), pasted)
	onMain(func() { e.Undo() })
	wantLines(t, "after undoing both pastes", lines(t, e), Parse(in))
	paste(9, 9, "fett linkfett link")
	wantLines(t, "pasting after undo", lines(t, e), pasted)
	// Each address has one mark, however often the text comes back.
	var before, after int
	onMain(func() {
		before = e.Buffer().TagTable().Size()
		for range 5 {
			e.Undo()
			e.Redo()
		}
		after = e.Buffer().TagTable().Size()
	})
	if after != before {
		t.Errorf("%d text tags after undoing and redoing, %d before", after, before)
	}
}
