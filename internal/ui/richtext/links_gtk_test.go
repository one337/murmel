package richtext

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/one337/murmel/internal/ui/gsignaltest"
)

// launched records the links Murmel handed to the desktop.
type launched struct {
	mu   sync.Mutex
	uris []string
}

func (l *launched) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.uris...)
}

func recordLaunches(t *testing.T) *launched {
	rec := &launched{}
	real := launch
	launch = func(parent *gtk.Window, uri string) {
		if parent == nil {
			t.Errorf("link %s opened without a parent window", uri)
		}
		rec.mu.Lock()
		rec.uris = append(rec.uris, uri)
		rec.mu.Unlock()
	}
	t.Cleanup(func() { launch = real })
	return rec
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var ok bool
		onMain(func() { ok = cond() })
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func buttonLabelled(w gtk.Widgetter, label string) *gtk.Button {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if b, ok := coreglib.BaseObject(c).Cast().(*gtk.Button); ok && b.Label() == label {
			return b
		}
		if b := buttonLabelled(c, label); b != nil {
			return b
		}
	}
	return nil
}

// TestGTKLinkClicksGoThroughMurmel: a click on a link (the label's
// activate-link) opens allowed links through the launcher, asks first
// where the scheme starts another app or the text names another address,
// and never lets GTK open a link itself.
func TestGTKLinkClicksGoThroughMurmel(t *testing.T) {
	needGTK(t)
	rec := recordLaunches(t)
	var win *adw.Window
	var label *gtk.Label
	onMain(func() {
		box := Build(Parse(`<a href="https://example.org/rules">rules</a> <a href="https://evil.example/">example.org</a> `+
			`<a href="steam://run/1">play</a>`), Options{Selectable: true})
		win = adw.NewWindow()
		win.SetDefaultSize(400, 300)
		win.SetContent(box)
		win.Present()
		label = gtk.BaseWidget(box).FirstChild().(*gtk.Label)
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	click := func(uri string) {
		t.Helper()
		var handled bool
		onMain(func() { handled = gsignaltest.EmitStringBool(label, "activate-link", uri) })
		if !handled {
			t.Errorf("activate-link %s returned %v: GTK would open it itself", uri, handled)
		}
	}
	dialog := func() *adw.AlertDialog {
		var d *adw.AlertDialog
		onMain(func() {
			if v := win.VisibleDialog(); v != nil {
				d, _ = coreglib.BaseObject(v).Cast().(*adw.AlertDialog)
			}
		})
		return d
	}
	answer := func(button string) {
		t.Helper()
		waitFor(t, "the question", func() bool { return win.VisibleDialog() != nil })
		onMain(func() {
			b := buttonLabelled(win.VisibleDialog(), button)
			if b == nil {
				t.Errorf("no %q button in the question", button)
				return
			}
			b.Emit("clicked")
		})
		waitFor(t, "the question to close", func() bool { return win.VisibleDialog() == nil })
	}

	onMain(func() {
		if !label.HasTooltip() {
			t.Error("a label with links shows no tooltip")
		}
	})

	click("https://example.org/rules")
	if got := rec.all(); len(got) != 1 || got[0] != "https://example.org/rules" {
		t.Fatalf("plain link: launched %q", got)
	}

	click("javascript:alert(1)")
	if d := dialog(); d != nil || len(rec.all()) != 1 {
		t.Fatalf("a scheme that is never opened: dialog %v, launched %q", d != nil, rec.all())
	}

	click("https://evil.example/")
	waitFor(t, "the question for a misleading text", func() bool { return win.VisibleDialog() != nil })
	if d := dialog(); d == nil || !strings.Contains(d.Body(), "example.org") || !strings.Contains(d.Body(), "https://evil.example/") {
		t.Fatalf("misleading text: no question naming text and target")
	}
	if len(rec.all()) != 1 {
		t.Fatalf("misleading link opened before the answer: %q", rec.all())
	}
	answer("_Open Link")
	if got := rec.all(); len(got) != 2 || got[1] != "https://evil.example/" {
		t.Fatalf("after Open Link: launched %q", got)
	}

	click("steam://run/1")
	waitFor(t, "the question for another app", func() bool { return win.VisibleDialog() != nil })
	if d := dialog(); d == nil || !strings.Contains(d.Body(), "steam://run/1") {
		t.Fatalf("steam link: no question showing the whole link")
	}
	answer("_Cancel")
	if got := rec.all(); len(got) != 2 {
		t.Fatalf("steam link opened after Cancel: %q", got)
	}
}

// TestGTKLinkUnderThePointer: the tooltip's lookup finds the link under a
// point of the shown label, also in a wrapped second line, and none
// beside the links.
func TestGTKLinkUnderThePointer(t *testing.T) {
	needGTK(t)
	var win *gtk.Window
	var label *gtk.Label
	var blocks []Block
	onMain(func() {
		blocks = Parse(`Rules: <a href="https://example.org/rules">the rules</a> and then quite a lot more text so that the line wraps ` +
			`before https://example.net/second`)
		box := Build(blocks, Options{Selectable: true})
		win = gtk.NewWindow()
		win.SetDefaultSize(240, 300)
		win.SetChild(box)
		win.Present()
		label = gtk.BaseWidget(box).FirstChild().(*gtk.Label)
		// Taller than its text, centred: the layout does not start at the
		// label's top left.
		label.SetSizeRequest(-1, 200)
		label.SetYAlign(0.5)
	})
	t.Cleanup(func() { onMain(win.Destroy) })
	waitFor(t, "the label's layout", func() bool { return label.Width() > 0 })
	onMain(func() {
		if _, oy := label.LayoutOffsets(); oy <= 0 {
			t.Errorf("layout offset %d: the test does not cover offsets", oy)
		}
	})
	onMain(func() {
		ranges := linkRanges(blocks[0].Markup)
		if len(ranges) != 2 {
			t.Errorf("ranges %v, want 2", ranges)
			return
		}
		ox, oy := label.LayoutOffsets()
		at := func(index int) (int, int) {
			r := label.Layout().IndexToPos(index)
			return ox + r.X()/pango.SCALE + 2, oy + r.Y()/pango.SCALE + r.Height()/pango.SCALE/2
		}
		for i, want := range []string{"https://example.org/rules", "https://example.net/second"} {
			x, y := at(ranges[i][0] + 1)
			if got := linkAt(label, ranges, blocks[0].Links, x, y); got != want {
				t.Errorf("link %d at %d,%d: %q, want %q", i, x, y, got, want)
			}
		}
		if second, first := label.Layout().IndexToPos(ranges[1][0]), label.Layout().IndexToPos(0); second.Y() == first.Y() {
			t.Error("the second link is not on a wrapped line: the test does not cover wrapping")
		}
		for _, i := range []int{1, ranges[0][0] - 1, ranges[0][1]} {
			if x, y := at(i); linkAt(label, ranges, blocks[0].Links, x, y) != "" {
				t.Errorf("a link found on plain text (index %d)", i)
			}
		}
	})
}
