package richtext

import (
	"strings"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/ui/atspitest"
	"github.com/one337/murmel/internal/ui/clicktest"
)

// shownList shows html, which has one list, in a window that wide.
func shownList(t *testing.T, html string, width int, opt Options) (win *gtk.Window, list *listText) {
	t.Helper()
	onMain(func() {
		box, _, lists := BuildText(Parse(html), opt)
		for _, l := range lists {
			if l, ok := l.(*listText); ok {
				if list != nil {
					t.Error("more than one list")
				}
				list = l
			}
		}
		// Not as high as the window.
		box.SetVAlign(gtk.AlignStart)
		win = gtk.NewWindow()
		win.SetDefaultSize(width, 500)
		win.SetChild(box)
		win.Present()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	if list == nil {
		t.Fatal("no list")
	}
	waitFor(t, "the list", func() bool { return win.IsActive() && list.view.Width() > 0 && list.view.Mapped() })
	return win, list
}

// clipText is the text on the clipboard.
func clipText(t *testing.T, w *gtk.Widget) string {
	t.Helper()
	var text *string
	onMain(func() {
		clip := w.Clipboard()
		clip.ReadTextAsync(t.Context(), func(res gio.AsyncResulter) {
			s, _ := clip.ReadTextFinish(res)
			text = &s
		})
	})
	waitFor(t, "the clipboard", func() bool { return text != nil })
	return *text
}

// middle is the middle of the label on the screen.
func middle(t *testing.T, l gtk.Widgetter) (x, y int) {
	t.Helper()
	waitFor(t, "the place of the text", func() (ok bool) { x, y, ok = clicktest.Center(l); return ok })
	return x, y
}

// Dragging the pointer selects from one item to another, with the markers of
// those between; copying gives this as plain text.
func TestGTKListSelectsOverItems(t *testing.T) {
	needGTK(t)
	_, list := shownList(t, `<ol><li>aaaa</li><li><b>bb</b> <font color="red">cc</font><ul><li>dd</li></ul></li><li>eeee</li></ol>`, 300, Options{Selectable: true})
	x, from := middle(t, list.items[0].label)
	_, to := middle(t, list.items[3].label)
	if err := clicktest.Drag(x, from, to); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a selection", func() bool { return list.view.Buffer().HasSelection() })
	onMain(func() { list.view.Emit("copy-clipboard") })
	got := clipText(t, &list.view.Widget)
	if !strings.HasPrefix(got, "a") || !strings.Contains(got, "a\n2. bb cc\n◦ dd\n3. e") || !strings.HasSuffix(got, "e") {
		t.Errorf("copied %q", got)
	}
	onMain(func() {
		if formats := list.view.Clipboard().Content().RefFormats(); formats.ContainGType(gtk.GTypeTextBuffer) {
			t.Error("the marks are copied, too")
		}
		list.SetSelectable(false)
		if list.view.Buffer().HasSelection() {
			t.Error("still selected when it cannot be")
		}
	})
}

// The text that is selected is where it is drawn, in every width and
// format, also after the width changed.
func TestGTKListSelectionIsWhereTheTextIs(t *testing.T) {
	needGTK(t)
	win, list := shownList(t, `<ol start="8"><li>one <b>bold</b> two</li><li>a text with <span style="font-size:18pt">large</span> and <small>small</small> parts and <tt>mono</tt> ones`+
		`<br/>and<br/><br/>more lines that wrap<ul><li>x<sub>2</sub> y<sup>3</sup> and <span style="vertical-align:sub;font-size:18pt">low</span> letters <a href="https://example.org/">link</a></li>`+
		`<li><font color="#ff0000"><u>red</u></font> Donaudampfschifffahrtsgesellschaftskapitän</li></ul></li><li>last</li></ol>`, 600, Options{Selectable: true})
	onMain(func() {
		list.place()
		b := list.view.Buffer()
		b.SelectRange(b.StartIter(), b.EndIter())
	})
	for _, width := range []int{600, 420, 300, 230, 180, 520} {
		onMain(func() { win.SetDefaultSize(width, 500) })
		waitFor(t, "the width", func() bool { return win.Width() == width && list.placed })
		onMain(func() {
			b := list.view.Buffer()
			if !b.HasSelection() {
				t.Error("the selection is gone")
			}
			line := 0
			for _, it := range list.items {
				at, _ := it.label.ComputeBounds(list.view)
				_, oy := it.label.LayoutOffsets()
				text := it.label.Text()
				start, _ := b.IterAtLine(line)
				base := start.Offset()
				if it.marker != "" {
					base += len([]rune(it.marker)) + 1
				}
				for i, r := range []rune(text) {
					if r == '\n' {
						continue
					}
					pos := it.label.Layout().IndexToPos(len(string([]rune(text)[:i])))
					view := list.view.IterLocation(b.IterAtOffset(base + i))
					dx := float64(view.X()) - float64(at.X()) - float64(pos.X())/pango.SCALE
					// Text of another size has another top and bottom.
					dy := float64(view.Y()) + float64(view.Height())/2 - float64(at.Y()) - float64(oy) - (float64(pos.Y())+float64(pos.Height())/2)/pango.SCALE
					if max(dx, -dx) > 4 || max(dy, -dy) > 6 {
						t.Errorf("%d px: %q in %.20q is %.1f, %.1f px beside", width, r, text, dx, dy)
						break
					}
				}
				line += 1 + strings.Count(text, "\n")
			}
			if line != b.LineCount() {
				t.Errorf("%d lines, want %d", b.LineCount(), line)
			}
		})
	}
}

// A click on a link in a list opens it; dragging over it selects.
func TestGTKListLinks(t *testing.T) {
	needGTK(t)
	rec := recordLaunches(t)
	_, list := shownList(t, `<ul><li>a</li><li><a href="https://example.org/x">a link</a></li><li>c</li></ul>`, 300, Options{Selectable: true})
	link := list.items[1].label
	x, y := middle(t, link)
	if err := clicktest.Click(x, y); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the link", func() bool { return len(rec.all()) == 1 })
	waitFor(t, "the pointer on the link", func() bool { return list.view.Cursor().Name() == "pointer" })
	_, to := middle(t, list.items[2].label)
	if err := clicktest.Drag(x, y, to); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a selection", func() bool { return list.view.Buffer().HasSelection() })
	if got := rec.all(); len(got) != 1 || got[0] != "https://example.org/x" {
		t.Errorf("opened %v", got)
	}
	// Also when it ends on the same link.
	onMain(func() { list.view.Buffer().PlaceCursor(list.view.Buffer().StartIter()) })
	_, long := shownList(t, `<ul><li><a href="https://example.org/long">`+strings.Repeat("a long link ", 9)+`</a></li></ul>`, 300, Options{Selectable: true})
	x, y = middle(t, long.items[0].label)
	if err := clicktest.Drag(x, y-15, y+15); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a selection in the link", func() bool { return long.view.Buffer().HasSelection() })
	time.Sleep(50 * time.Millisecond)
	if got := rec.all(); len(got) != 1 {
		t.Errorf("opened %v", got)
	}
	onMain(func() {
		at, _ := link.ComputeBounds(list.view)
		px, py := int(at.X())+5, int(at.Y())+5
		if got := list.linkAt(px, py); got != "https://example.org/x" {
			t.Errorf("link %q", got)
		}
		if got := list.linkAt(px, 1); got != "" {
			t.Errorf("link %q beside it", got)
		}
		ctrls := list.view.ObserveControllers()
		press := func(y int) {
			for i := range ctrls.NItems() {
				if g, ok := ctrls.Item(i).Cast().(*gtk.GestureClick); ok && g.Button() == 0 && g.PropagationPhase() == gtk.PhaseCapture {
					g.Emit("pressed", 1, float64(px), float64(y))
				}
			}
		}
		press(1)
		if list.view.ActivateAction("link.copy", nil); list.copy.Enabled() || list.open.Enabled() {
			t.Error("the menu has a link where there is none")
		}
		press(py)
		if !list.open.Enabled() || !list.view.ActivateAction("link.copy", nil) {
			t.Error("the menu has no link")
		}
	})
	if got := clipText(t, &list.view.Widget); got != "https://example.org/x" {
		t.Errorf("copied %q", got)
	}
}

// Tab goes to the links, and to the text only when it can be selected.
func TestGTKListKeyboard(t *testing.T) {
	needGTK(t)
	win, list := shownList(t, `<ul><li><a href="https://example.org/1">one</a> and <a href="https://example.org/2">two</a></li><li>three</li></ul>`, 300, Options{})
	walk := func() (stops []string) {
		onMain(func() {
			win.SetFocus(nil)
			for win.Child(); len(stops) < 9 && gtk.BaseWidget(win.Child()).ChildFocus(gtk.DirTabForward); {
				switch w := win.Focus(); {
				case coreglib.ObjectEq(w, list.view):
					stops = append(stops, "text")
				case coreglib.ObjectEq(w, list.items[0].label):
					stops = append(stops, "link")
				default:
					stops = append(stops, "other")
				}
			}
		})
		return stops
	}
	links := "link link"
	if got := strings.Join(walk(), " "); got != links {
		t.Errorf("stops %q, want %q", got, links)
	}
	onMain(func() { list.SetSelectable(true) })
	if got := strings.Join(walk(), " "); got != "text "+links {
		t.Errorf("stops %q, want the text and %q", got, links)
	}
	onMain(func() {
		list.view.GrabFocus()
		list.view.Emit("move-cursor", gtk.MovementDisplayLines, 1, true)
		if start, end, ok := list.view.Buffer().SelectionBounds(); !ok || list.view.Buffer().Text(start, end, false) != "• one and two\n" {
			t.Error("Shift+Down does not select the first item")
		}
	})
}

// Screen readers get the text of a list once: the text for selecting, which
// has the markers, while the focus is in it, and else the rows with the links.
func TestGTKListTextForScreenReaders(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKListTextForScreenReaders") {
		return
	}
	win, list := shownList(t, `<ol><li>one</li><li><a href="https://example.org/">two</a></li></ol>`, 300, Options{})
	root := atspitest.Root(t)
	got := func() string {
		var all []string
		var walk func(atspitest.Node)
		walk = func(node atspitest.Node) {
			switch role := node.Role(); role {
			case "label":
				all = append(all, node.Name())
			case "text box", "link":
				all = append(all, role)
			}
			for _, c := range node.Children() {
				walk(c)
			}
		}
		walk(root)
		return strings.Join(all, ", ")
	}
	wait := func(when, want string) {
		t.Helper()
		is := ""
		for end := time.Now().Add(5 * time.Second); is != want && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			is = got()
		}
		if is != want {
			t.Errorf("%s: %q, want %q", when, is, want)
		}
	}
	const rows = "1., one, 2., two, link"
	wait("not selectable", rows)
	onMain(func() { list.SetSelectable(true) })
	time.Sleep(200 * time.Millisecond)
	wait("selectable", rows)
	onMain(func() { list.view.GrabFocus() })
	wait("with the focus", "text box")
	onMain(func() {
		if got := list.view.Buffer().Text(list.view.Buffer().StartIter(), list.view.Buffer().EndIter(), false); got != "1. one\n2. two" {
			t.Errorf("text %q", got)
		}
		win.ChildFocus(gtk.DirTabForward)
	})
	wait("with the focus on the link", rows)
	onMain(func() { list.view.GrabFocus() })
	wait("with the focus again", "text box")
	onMain(func() { list.SetSelectable(false) })
	wait("not selectable any more", rows)
}

// A click into a list that is higher than the window does not scroll it.
// Many items are selected without a delay.
func TestGTKLongList(t *testing.T) {
	needGTK(t)
	var win *gtk.Window
	var scroll *gtk.ScrolledWindow
	var list *listText
	onMain(func() {
		start := time.Now()
		box, _, lists := BuildText(Parse("<ol>"+strings.Repeat("<li>an item with <b>some</b> text</li>", maxItems)+"</ol>"), Options{Selectable: true})
		list = lists[0].(*listText)
		t.Logf("built in %v", time.Since(start))
		scroll = gtk.NewScrolledWindow()
		view := NewViewport()
		view.SetChild(box)
		scroll.SetChild(view)
		win = gtk.NewWindow()
		win.SetDefaultSize(300, 300)
		win.SetChild(scroll)
		win.Present()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	waitFor(t, "the list", func() bool { return win.IsActive() && scroll.VAdjustment().Upper() > 5000 })
	onMain(func() { scroll.VAdjustment().SetValue(4000) })
	waitFor(t, "the place of the list", func() bool {
		at, ok := list.view.ComputeBounds(scroll)
		return ok && int(at.Y()) == -4000
	})
	waitFor(t, "the lines", func() bool {
		b := list.view.Buffer()
		last := b.IterAtOffset(b.CharCount())
		y, height := list.view.LineYrange(last)
		end := y + height - list.view.Height()
		return list.placed && max(end, -end) <= 3
	})
	if err := clicktest.Drag(100, 100, 200); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a selection", func() bool { return list.view.Buffer().HasSelection() })
	onMain(func() {
		if at := scroll.VAdjustment().Value(); at != 4000 {
			t.Errorf("scrolled to %v", at)
		}
		start, end, _ := list.view.Buffer().SelectionBounds()
		if n := end.Line() - start.Line(); n < 3 || n > 6 {
			t.Errorf("%d lines selected", n)
		}
		list.placed = false
		before := time.Now()
		list.place()
		t.Logf("placed in %v", time.Since(before))
	})
}

// A list in a table is selected as elsewhere, in a centred cell too, and its
// menu has the entry of the table.
func TestGTKListInATable(t *testing.T) {
	needGTK(t)
	win, list := shownList(t, `<table><tr><td align="center"><ul><li>one</li><li>two and more</li></ul></td><td>x</td></tr></table>`, 300,
		Options{Selectable: true, CopyTable: func(html string) string { return html }})
	waitFor(t, "the place of the text", func() bool { return list.placed && win.Width() == 300 })
	onMain(func() {
		b := list.view.Buffer()
		if got := b.Text(b.StartIter(), b.EndIter(), false); got != "• one\n• two and more" {
			t.Errorf("text %q", got)
		}
		for i, it := range list.items {
			at, _ := it.label.ComputeBounds(list.view)
			line, _ := b.IterAtLine(i)
			view := list.view.IterLocation(line)
			if y := view.Y() + view.Height()/2; y < int(at.Y()) || y > int(at.Y()+at.Height()) {
				t.Errorf("line %d is at %d px, drawn at %v", i, y, at.Y())
			}
		}
		if list.view.ExtraMenu() == nil || !list.view.ActivateAction("table.copy", nil) {
			t.Error("the table cannot be copied from the list")
		}
		n := 0
		menu := gio.BaseMenuModel(list.view.ExtraMenu())
		for i := range menu.NItems() {
			n += gio.BaseMenuModel(menu.ItemLink(i, "section")).NItems()
		}
		if n != 3 {
			t.Errorf("%d entries in the menu, want 3", n)
		}
	})
}
