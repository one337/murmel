package richtext

import (
	"runtime"
	"strings"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/ui/atspitest"
)

// left is where w starts in the box.
func left(t *testing.T, w, box gtk.Widgetter) int {
	r, ok := gtk.BaseWidget(w).ComputeBounds(box)
	if !ok {
		t.Error("no place")
		return -1
	}
	return int(r.X())
}

// The text of the items starts at the same place on every line, whatever
// the marker and the font size, and deeper levels are indented; nothing
// gets wider than a narrow window.
func TestGTKListItemsHang(t *testing.T) {
	needGTK(t)
	const html = `text<ol start="9"><li>one</li><li>two<br/>lines and a long text that has to wrap in a window that is this narrow</li>` +
		`<li>three<ul><li>four</li></ul>after<img src="https://example.org/a.png"/></li></ol>`
	for _, class := range []string{"body", "title-1"} {
		var win *gtk.Window
		var box *gtk.Box
		var texts []*gtk.Label
		onMain(func() {
			box, texts, _ = BuildText(Parse(html), Options{})
			for _, l := range texts {
				l.AddCSSClass(class)
			}
			win = gtk.NewWindow()
			win.SetDefaultSize(300, 500)
			win.SetChild(box)
			win.Present()
		})
		t.Cleanup(func() { onMain(func() { win.Destroy() }) })
		waitFor(t, "the text", func() bool { return len(texts) == 6 && texts[5].Width() > 0 })
		onMain(func() {
			if w := box.Width(); w > 300 {
				t.Errorf("%s: %d px wide", class, w)
			}
			x := left(t, texts[1], box)
			if x < 20 || left(t, texts[2], box) != x || left(t, texts[3], box) != x || left(t, texts[5], box) != x {
				t.Errorf("%s: the items start at %d, %d, %d and %d px", class, x, left(t, texts[2], box), left(t, texts[3], box), left(t, texts[5], box))
			}
			if deeper := left(t, texts[4], box); deeper < x+10 {
				t.Errorf("%s: the inner list starts at %d px, the outer at %d", class, deeper, x)
			}
			if texts[2].Layout().LineCount() < 3 {
				t.Errorf("%s: the long item does not wrap", class)
			}
			// The marker stands on the first line of its item.
			marker := gtk.BaseWidget(texts[2].PrevSibling()).Cast().(*gtk.Label)
			_, my := marker.LayoutOffsets()
			_, ty := texts[2].LayoutOffsets()
			mb, _ := marker.ComputeBounds(box)
			tb, _ := texts[2].ComputeBounds(box)
			at := func(l *gtk.Label, y, off int) int { return y + off + l.Layout().Baseline()/1024 }
			if m, f := at(marker, int(mb.Y()), my), at(texts[2], int(tb.Y()), ty); m < f-1 || m > f+1 {
				t.Errorf("%s: the marker stands at %d px, the first line at %d", class, m, f)
			}
			if marker.Text() != "10." {
				t.Errorf("marker %q", marker.Text())
			}
		})
	}
}

// An empty line before and after a list is as high as a line.
func TestGTKEmptyLinesAroundLists(t *testing.T) {
	needGTK(t)
	onMain(func() {
		height := func(html string) int {
			_, h, _, _ := Build(Parse(html), Options{}).Measure(gtk.OrientationVertical, -1)
			return h
		}
		line := height("a<br/>a") - height("a")
		plain := height("a<ul><li>b</li></ul>c")
		if got := height("a<br/><ul><li>b</li></ul>c") - plain; got != line {
			t.Errorf("before the list: %d px, want %d", got, line)
		}
		if got := height("a<ul><li>b</li></ul><br/>c") - plain; got != line {
			t.Errorf("after the list: %d px, want %d", got, line)
		}
	})
}

// Screen readers get the marker and the text of an item one after the other.
func TestGTKListsForScreenReaders(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKListsForScreenReaders") {
		return
	}
	var win *gtk.Window
	onMain(func() {
		win = gtk.NewWindow()
		win.SetChild(Build(Parse(`<ol start="4"><li>one</li><li>two<ul><li>three</li></ul></li></ol>`), Options{}))
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	want := "4. one 5. two ◦ three"
	got := ""
	root := atspitest.Root(t)
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		var names []string
		var walk func(atspitest.Node)
		walk = func(n atspitest.Node) {
			if n.Role() == "label" && n.Name() != "" {
				names = append(names, n.Name())
			}
			for _, c := range n.Children() {
				walk(c)
			}
		}
		walk(root)
		if got = strings.Join(names, " "); got == want {
			return
		}
	}
	t.Errorf("screen readers get %q, want %q", got, want)
}

// A list is freed when it goes away.
func TestGTKListIsFreed(t *testing.T) {
	needGTK(t)
	freed := false
	var win *gtk.Window
	onMain(func() {
		win = gtk.NewWindow()
		box, _, lists := BuildText(Parse(`<ul><li>one <a href="https://example.org/">two</a></li></ul>`), Options{Selectable: true})
		win.SetChild(box)
		coreglib.WeakRefObject(lists[0].(*listText).view, func() { freed = true })
		win.Present()
	})
	t.Cleanup(func() { onMain(func() { win.Destroy() }) })
	waitFor(t, "the text", func() bool { return gtk.BaseWidget(win.Child()).IsDrawable() })
	onMain(func() {
		if !gtk.BaseWidget(win.Child()).ChildFocus(gtk.DirTabForward) {
			t.Error("the list takes no focus")
		}
		win.SetChild(nil)
	})
	waitFor(t, "the text to be freed", func() bool {
		runtime.GC()
		return freed
	})
}
