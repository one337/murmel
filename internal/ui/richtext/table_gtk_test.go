package richtext

import (
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/ui/atspitest"
)

// find returns the widgets of type T in w, in order.
func find[T gtk.Widgetter](w gtk.Widgetter) []T {
	var out []T
	if t, ok := w.(T); ok {
		out = append(out, t)
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		out = append(out, find[T](c)...)
	}
	return out
}

// tableHTML is a table of rows×columns with text in the cells.
func tableHTML(rows, columns int, text string) string {
	var b strings.Builder
	b.WriteString("<table>")
	for r := range rows {
		b.WriteString("<tr>")
		for c := range columns {
			fmt.Fprintf(&b, "<td>%s %d.%d</td>", text, r, c)
		}
		b.WriteString("</tr>")
	}
	b.WriteString("</table>")
	return b.String()
}

// In a narrow and in a wide window every cell shows all of its text. A
// table with few columns wraps to fit, one with many scrolls sideways;
// neither leaves empty space below.
func TestGTKTableShowsEveryCell(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct {
		name    string
		html    string
		width   int
		scrolls bool // sideways, at this width
	}{
		{"few columns, narrow", tableHTML(3, 2, "Every Thursday at eight, all are welcome"), 260, false},
		{"few columns, wide", tableHTML(3, 2, "Every Thursday at eight, all are welcome"), 900, false},
		{"many columns, narrow", tableHTML(3, 7, "Thursday at eight"), 260, true},
		{"three columns, narrow", tableHTML(3, 3, "Donnerstag um acht Uhr abends"), 330, false},
		{"three columns, wide", tableHTML(3, 3, "Donnerstag um acht Uhr abends"), 900, false},
		{"many columns, wide", tableHTML(3, 5, "Day"), 900, false},
		{"over columns", `<table><tr><th colspan="2">Our long list of all the games we play here</th></tr><tr><td>one</td><td>two</td></tr></table>`, 260, false},
		{"a long word", tableHTML(2, 2, "Donaudampfschifffahrtsgesellschaftskapitän"), 260, false},
	} {
		var win *gtk.Window
		var box *gtk.Box
		var texts []*gtk.Label
		onMain(func() {
			box, texts, _ = BuildText(Parse(tt.html), Options{})
			outer := gtk.NewScrolledWindow()
			outer.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
			view := NewViewport()
			view.SetChild(box)
			outer.SetChild(view)
			win = gtk.NewWindow()
			win.SetDefaultSize(tt.width, 500)
			win.SetChild(outer)
			win.Present()
		})
		t.Cleanup(func() { onMain(func() { win.Destroy() }) })
		// A table in a scrolled window follows the space it gets.
		last, same := -1, 0
		waitFor(t, "the table", func() bool {
			if h := box.Height(); h == last && h > 0 {
				same++
			} else {
				last, same = h, 0
			}
			return same > 4
		})
		onMain(func() {
			if win.Width() > tt.width {
				t.Errorf("%s: the window is %d px wide, want %d", tt.name, win.Width(), tt.width)
			}
			grid := find[*gtk.Grid](box)[0]
			scrolled := find[*gtk.ScrolledWindow](box)
			visible := box.Width()
			if len(scrolled) > 0 {
				adj := scrolled[0].HAdjustment()
				if got := adj.Upper() > adj.PageSize(); got != tt.scrolls {
					t.Errorf("%s: scrolls %v, want %v", tt.name, got, tt.scrolls)
				}
				if h, g := scrolled[0].Height(), grid.Height(); h != g {
					t.Errorf("%s: %d px high for a table of %d px", tt.name, h, g)
				}
			} else if tt.scrolls {
				t.Errorf("%s: does not scroll", tt.name)
			} else if grid.Width() > visible {
				t.Errorf("%s: %d px wide in %d px", tt.name, grid.Width(), visible)
			}
			if _, want, _, _ := grid.Measure(gtk.OrientationVertical, grid.Width()); grid.Height() != want {
				t.Errorf("%s: the table is %d px high and needs %d", tt.name, grid.Height(), want)
			}
			for _, l := range texts {
				if l.Ellipsize() != pango.EllipsizeNone || !l.Wrap() {
					t.Errorf("%s: %q can be cut off", tt.name, l.Text())
				}
				if least, _, _, _ := l.Measure(gtk.OrientationVertical, l.Width()); l.Height() < least {
					t.Errorf("%s: %q has %d px of height and needs %d", tt.name, l.Text(), l.Height(), least)
				}
			}
		})
	}
}

// Words break in a table only as long as that spares scrolling sideways;
// very long ones always do.
func TestGTKTableWords(t *testing.T) {
	needGTK(t)
	const word, long = "Wochenendveranstaltung", "Donaudampfschifffahrtsgesellschaftskapitänsmütze"
	html := "<table><tr>" + strings.Repeat("<td>"+word+"</td>", 4) + `</tr><tr><td colspan="2">` + word + "</td><td>a</td><td>b</td><td>" + long + "</td></tr></table>"
	var win *gtk.Window
	var texts []*gtk.Label
	var scroll *gtk.ScrolledWindow
	onMain(func() {
		var box *gtk.Box
		box, texts, _ = BuildText(Parse(html), Options{})
		scroll = find[*gtk.ScrolledWindow](box)[0]
		win = gtk.NewWindow()
		win.SetDefaultSize(260, 400)
		win.SetChild(box)
		win.Present()
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	// broken reports whether the text of l, one word, is on several lines.
	broken := func(l *gtk.Label) bool { return l.Layout().LineCount() > 1 }
	scrolls := func() bool { adj := scroll.HAdjustment(); return adj.Upper() > adj.PageSize() }
	state := func(whole bool) func() bool {
		return func() bool {
			return win.Width() > 0 && broken(texts[0]) != whole && broken(texts[4]) != whole && scrolls() == whole
		}
	}
	waitFor(t, "whole words in the narrow window", state(true))
	// The cells wrap differently at once, but get their new width later.
	waitFor(t, "the long word in its new width", func() bool { l := texts[7]; return l.Text() == long && l.Layout().LineCount() <= 3 })
	onMain(func() {
		for i, l := range texts {
			if got := broken(l); got != (l.Text() == long) {
				t.Errorf("text %d, %q, in several lines: %v", i, l.Text(), got)
			}
			if n := l.Layout().LineCount(); n > 3 {
				t.Errorf("text %d, %q, in %d lines", i, l.Text(), n)
			}
		}
	})
	// As narrow as it gets without scrolling: words break.
	onMain(func() { win.SetDefaultSize(560, 400) })
	waitFor(t, "broken words in a window they fit", func() bool { return broken(texts[0]) && !scrolls() })
	onMain(func() { win.SetDefaultSize(260, 400) })
	waitFor(t, "whole words again", state(true))
}

// Beside a picture of the sender a table is as high as its text, and it is
// no stop for the keyboard while all of it is in view.
func TestGTKTableInARow(t *testing.T) {
	needGTK(t)
	for _, width := range []int{360, 900} {
		var row, box *gtk.Box
		onMain(func() {
			box = Build(Parse("<p>a</p>"+tableHTML(2, 2, "Every Thursday at eight, all are welcome")), Options{})
			box.SetHExpand(true)
			row = gtk.NewBox(gtk.OrientationHorizontal, 8)
			row.Append(gtk.NewLabel("x"))
			row.Append(box)
			row.SetVAlign(gtk.AlignStart)
			win := gtk.NewWindow()
			win.SetDefaultSize(width, 600)
			win.SetChild(row)
			win.Present()
			t.Cleanup(func() { onMain(win.Destroy) })
		})
		var got, want int
		waitFor(t, fmt.Sprintf("the table at %d px", width), func() bool {
			grid := find[*gtk.Grid](box)[0]
			if grid.Width() == 0 {
				return false
			}
			_, table, _, _ := grid.Measure(gtk.OrientationVertical, grid.Width())
			_, text, _, _ := gtk.BaseWidget(box.FirstChild()).Measure(gtk.OrientationVertical, box.Width())
			got, want = row.Height(), table+text+box.Spacing()
			return got == want
		})
		onMain(func() {
			if row.ChildFocus(gtk.DirTabForward) {
				t.Errorf("at %d px: the table takes the focus", width)
			}
		})
	}
}

// Cells stand in their place, headers stand out, and links in cells open
// like others.
func TestGTKTableCells(t *testing.T) {
	needGTK(t)
	onMain(func() {
		box, texts, _ := BuildText(Parse(`a<table><tr><th colspan="2">H</th></tr><tr><td rowspan="2">b</td><td align="right"><a href="https://example.org/">c</a></td></tr><tr><td>d</td></tr></table>`), Options{Selectable: true})
		var got []string
		for _, l := range texts {
			got = append(got, l.Text())
			if !l.Selectable() {
				t.Errorf("%q cannot be selected", l.Text())
			}
		}
		if s := strings.Join(got, " "); s != "a H b c d" {
			t.Errorf("texts %q", s)
		}
		grid := find[*gtk.Grid](box)[0]
		var places []string
		for _, l := range texts[1:] {
			c, r, w, h := grid.QueryChild(l.Parent())
			places = append(places, fmt.Sprintf("%s:%d,%d,%d,%d", l.Text(), r, c, h, w))
			if head := gtk.BaseWidget(l.Parent()).HasCSSClass("header"); head != (l.Text() == "H") {
				t.Errorf("%q a header: %v", l.Text(), head)
			}
		}
		if s, want := strings.Join(places, " "), "H:0,0,1,2 b:1,0,2,1 c:1,1,1,1 d:2,1,1,1"; s != want {
			t.Errorf("cells at %s, want %s", s, want)
		}
		if texts[1].XAlign() != 0.5 || texts[3].XAlign() != 1 || texts[2].XAlign() != 0 {
			t.Error("cells are not aligned as they say")
		}
	})
}

// Screen readers hear the size of a table as its name.
func TestGTKTableIsNamed(t *testing.T) {
	needGTK(t)
	onMain(func() {
		box := Build(Parse(tableHTML(3, 2, "a")), Options{})
		if role := find[*gtk.Grid](box)[0].AccessibleRole(); role != gtk.AccessibleRoleGroup {
			t.Errorf("role %v, want a group", role)
		}
	})
	if got, want := Parse(tableHTML(3, 2, "a"))[0].Table.Size(), "Table with 3 rows and 2 columns"; got != want {
		t.Errorf("named %q, want %q", got, want)
	}
	if got, want := Parse(`<table><tr><td>a</td><td>b</td></tr></table>`)[0].Table.Size(), "Table with 1 row and 2 columns"; got != want {
		t.Errorf("named %q, want %q", got, want)
	}
}

// A table that scrolls is freed with its message.
func TestGTKTableIsFreed(t *testing.T) {
	needGTK(t)
	var win *gtk.Window
	var freed atomic.Int32
	const tables = 20
	onMain(func() {
		win = gtk.NewWindow()
		win.SetDefaultSize(260, 400)
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	for range tables {
		onMain(func() {
			box := Build(Parse(tableHTML(3, 7, "Thursday at eight")), Options{CopyTable: strings.Clone})
			coreglib.WeakRefObject(find[*gtk.Grid](box)[0], func() { freed.Add(1) })
			coreglib.WeakRefObject(find[*gtk.ScrolledWindow](box)[0], func() { freed.Add(1) })
			win.SetChild(box)
		})
		time.Sleep(30 * time.Millisecond) // shown, so that it fits itself in
	}
	onMain(func() { win.SetChild(nil) })
	for start := time.Now(); int(freed.Load()) < 2*tables; {
		runtime.GC()
		time.Sleep(20 * time.Millisecond)
		onMain(func() {})
		if time.Since(start) > leakDeadline {
			t.Fatalf("%d of %d still alive", 2*tables-int(freed.Load()), 2*tables)
		}
	}
}

// A table that wraps gets lower again when there is more space.
func TestGTKTableFollowsTheWidth(t *testing.T) {
	needGTK(t)
	var win *gtk.Window
	var box *gtk.Box
	onMain(func() {
		box = Build(Parse(tableHTML(3, 3, "Donnerstag um acht Uhr abends")), Options{})
		view := NewViewport()
		view.SetChild(box)
		scroll := gtk.NewScrolledWindow()
		scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
		scroll.SetChild(view)
		win = gtk.NewWindow()
		win.SetDefaultSize(330, 500)
		win.SetChild(scroll)
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	height := 0
	fits := func(width int) func() bool {
		return func() bool {
			grid := find[*gtk.Grid](box)[0]
			_, want, _, _ := grid.Measure(gtk.OrientationVertical, max(1, grid.Width()))
			height = grid.Height()
			return win.Width() == width && height == want
		}
	}
	waitFor(t, "the table to wrap", fits(330))
	narrow := height
	onMain(func() { win.SetDefaultSize(900, 500) })
	waitFor(t, "the table to use the space", fits(900))
	if height >= narrow {
		t.Errorf("%d px high in the wide window, %d px in the narrow one", height, narrow)
	}
	onMain(func() { win.SetDefaultSize(330, 500) })
	waitFor(t, "the table to wrap again", fits(330))
}

// Over AT-SPI a table is a group named with its size, with the text of
// every cell in reading order.
func TestGTKTableOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKTableOverATSPI") {
		return
	}
	onMain(func() {
		win := gtk.NewWindow()
		win.SetChild(Build(Parse(`<table><tr><th>Day</th><th>Time</th></tr><tr><td>Thursday</td><td>eight</td></tr></table>`), Options{}))
		win.Present()
		t.Cleanup(func() { onMain(win.Destroy) })
	})
	root := atspitest.Root(t)
	var tables []atspitest.Node
	for deadline := time.Now().Add(10 * time.Second); len(tables) == 0 && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		tables = root.Find("", "Table with 2 rows and 2 columns")
	}
	if len(tables) != 1 {
		t.Fatalf("%d tables with their size as the name, want 1", len(tables))
	}
	var texts []string
	var read func(n atspitest.Node)
	read = func(n atspitest.Node) {
		if n.Role() == "label" {
			texts = append(texts, n.Name())
		}
		for _, c := range n.Children() {
			read(c)
		}
	}
	read(tables[0])
	if got, want := strings.Join(texts, " "), "Day Time Thursday eight"; got != want {
		t.Errorf("cells read %q, want %q", got, want)
	}
}
