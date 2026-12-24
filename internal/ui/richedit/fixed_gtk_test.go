package richedit

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/atspitest"
)

const fixedTable = `<table border="1"><tr><th>Day</th><th>Time</th></tr><tr><td>Thursday</td><td><u>eight</u></td></tr></table>`

// labelsIn returns the text of the labels in w.
func labelsIn(w gtk.Widgetter) []string {
	var out []string
	if l, ok := w.(*gtk.Label); ok {
		out = append(out, l.Text())
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		out = append(out, labelsIn(c)...)
	}
	return out
}

// Backspace and Delete take a table or a separator line out as a whole, as
// one step; undo brings it back as it was.
func TestGTKEditorDeletesTables(t *testing.T) {
	needGTK(t)
	for _, block := range []string{fixedTable, `<hr width="50%"/>`} {
		html := `<p style="color:red">a</p>` + block + `<p style="color:blue">b</p>`
		for name, del := range map[string]func(e *Editor){
			"Backspace behind it": func(e *Editor) {
				e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(3)) // "a\n□|\nb"
				keyBackspace(e)
			},
			"Delete before it": func(e *Editor) {
				e.Buffer().PlaceCursor(e.Buffer().IterAtOffset(2))
				keyDelete(e)
			},
			"selected and deleted": func(e *Editor) {
				selectRange(e, 2, 3)
				keyBackspace(e)
			},
		} {
			e := shown(t, html)
			onMain(func() {
				if got := e.HTML(); got != html {
					t.Fatalf("loaded as %s", got)
				}
				del(e)
				got := e.HTML()
				if strings.Contains(got, block[:3]) || !strings.Contains(got, `<p style="color:red">a</p>`) || !strings.Contains(got, `<p style="color:blue">b</p>`) {
					t.Errorf("%s: saved as %s", name, got)
				}
				if !e.Undo() || e.HTML() != html || e.Changed() {
					t.Errorf("%s, taken back: %s", name, e.HTML())
				}
				if !e.Redo() || e.HTML() != got {
					t.Errorf("%s, made again: %s", name, e.HTML())
				}
			})
		}
	}
}

// The editor shows all of a table; nothing in it takes the focus. It never
// gets wider than the text, but scrolls.
func TestGTKEditorShowsTables(t *testing.T) {
	needGTK(t)
	var rows strings.Builder
	for r := range 8 {
		fmt.Fprintf(&rows, `<tr><td>row %d</td><td><a href="https://example.org/">a rather long text that needs its room</a></td><td>c</td><td>Wochenendveranstaltung</td><td>Wochenendveranstaltung</td></tr>`, r)
	}
	const width = 300
	var e *Editor
	onMain(func() {
		e = New(320)
		e.LoadHTML("<p>a</p><table>" + rows.String() + "</table><p>b</p><hr/>")
		scroll := gtk.NewScrolledWindow()
		scroll.SetChild(e.View())
		win := gtk.NewWindow()
		win.SetDefaultSize(width, 300)
		win.SetChild(scroll)
		win.Present()
		t.Cleanup(func() { onMain(win.Destroy) })
	})
	var box *gtk.Box
	waitOnMain(t, "the table", func() bool {
		for _, p := range e.placeholders {
			if b, _ := p.box.Get(); b == nil || b.Width() == 0 || b.Width() > width {
				return false
			}
		}
		box, _ = e.placeholders[0].box.Get()
		return len(e.placeholders) == 2
	})
	waitOnMain(t, "all of the table's height", func() bool {
		view := scrollIn(box).Child().(*gtk.Viewport)
		grid := gtk.BaseWidget(view.Child())
		_, needs, _, _ := grid.Measure(gtk.OrientationVertical, max(1, grid.Width()))
		return grid.Height() == needs && view.Height() == needs && box.Height() > needs
	})
	onMain(func() {
		labels := labelsIn(box)
		if n := len(labels); n != 8*5+1 || labels[n-1] != "Table · kept" || labels[n-5] != "a rather long text that needs its room" {
			t.Errorf("shows %q", labels)
		}
		if adj := scrollIn(box).HAdjustment(); adj.Upper() <= adj.PageSize() {
			t.Error("a table wider than the text does not scroll")
		}
		if box.ChildFocus(gtk.DirTabForward) {
			t.Error("something in the table takes the focus")
		}
		if _, ok := box.Pick(20, 20, gtk.PickDefault).(*gtk.Label); ok {
			t.Error("the text of the table takes clicks")
		}
	})
	small := shown(t, fixedTable)
	onMain(func() {
		box, _ := small.placeholders[0].box.Get()
		if got := strings.Join(labelsIn(box), "|"); got != "Day|Time|Thursday|eight|Table · kept" {
			t.Errorf("small table shows %q", got)
		}
	})
}

// Over AT-SPI a table has its size as its name and its content as its
// description.
func TestGTKEditorTableOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKEditorTableOverATSPI") {
		return
	}
	shown(t, "<p>a</p>"+fixedTable+"<hr/>")
	root := atspitest.Root(t)
	var tables []atspitest.Node
	for deadline := time.Now().Add(10 * time.Second); len(tables) == 0 && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		tables = root.Find("", "Table with 2 rows and 2 columns")
	}
	if len(tables) != 1 {
		t.Fatalf("%d tables with their size as the name, want 1", len(tables))
	}
	if got, want := tables[0].Description(), "Day, Time; Thursday, eight"; got != want {
		t.Errorf("described as %q, want %q", got, want)
	}
	if len(root.Find("", "Separator line")) != 1 {
		t.Error("the separator line has no name")
	}
}

// The cursor says what it comes to: in the text a table is one character
// without words. It is said once per visit, not while the field does not
// have the focus.
func TestGTKEditorSaysTables(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKEditorSaysTables") {
		return
	}
	e := shown(t, fixedTable+"<p>a</p><hr/><p>b</p>")
	root := atspitest.Root(t)
	said := root.Announcements(t)
	// GTK only sends what the field says once something asked for it.
	for deadline := time.Now().Add(10 * time.Second); len(root.Find("text box", "")) == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no text field on the accessibility bus")
		}
	}
	expect := func(when string, want ...string) {
		t.Helper()
		var got []string
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if got = said(); len(got) >= len(want) {
				break
			}
		}
		// Long enough for one that should not come.
		time.Sleep(300 * time.Millisecond)
		if got = said(); !slices.Equal(got, want) {
			t.Fatalf("%s: said %q, want %q", when, got, want)
		}
	}
	move := func(step gtk.MovementStep, count int) {
		onMain(func() { e.view.Emit("move-cursor", step, count, false) })
	}
	line := func(n int) {
		onMain(func() {
			it, _ := e.buffer.IterAtLine(n)
			e.buffer.PlaceCursor(it)
		})
	}
	line(1)
	line(0)
	expect("without the focus")
	line(1)
	onMain(func() {
		// Past the buttons before it.
		for i := 0; i < 5 && !e.view.IsFocus(); i++ {
			coreglib.BaseObject(e.view.Root()).Emit("move-focus", gtk.DirTabForward)
		}
		if !e.view.IsFocus() {
			t.Error("the text field did not get the focus")
		}
	})
	const table = "Table with 2 rows and 2 columns\nDay, Time; Thursday, eight"
	move(gtk.MovementDisplayLines, -1)
	expect("up to the table", table)
	move(gtk.MovementLogicalPositions, 1)
	expect("behind the table, on its line", table)
	move(gtk.MovementLogicalPositions, -1)
	expect("before the table, on its line", table)
	line(1)
	move(gtk.MovementLogicalPositions, -1)
	expect("from the line below to its end", table, table)
	line(1)
	move(gtk.MovementDisplayLines, 1)
	expect("down to the line", table, table, "Separator line")
}

// scrollIn is the scrolled window of the table in box.
func scrollIn(box *gtk.Box) *gtk.ScrolledWindow {
	for w := box.FirstChild(); w != nil; w = gtk.BaseWidget(w).NextSibling() {
		if s, ok := w.(*gtk.ScrolledWindow); ok {
			return s
		}
	}
	panic("no table")
}
