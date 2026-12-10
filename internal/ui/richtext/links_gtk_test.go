package richtext

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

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
	answer("Open Link")
	if got := rec.all(); len(got) != 2 || got[1] != "https://evil.example/" {
		t.Fatalf("after Open Link: launched %q", got)
	}

	click("steam://run/1")
	waitFor(t, "the question for another app", func() bool { return win.VisibleDialog() != nil })
	if d := dialog(); d == nil || !strings.Contains(d.Body(), "steam://run/1") {
		t.Fatalf("steam link: no question showing the whole link")
	}
	answer("Cancel")
	if got := rec.all(); len(got) != 2 {
		t.Fatalf("steam link opened after Cancel: %q", got)
	}
}
