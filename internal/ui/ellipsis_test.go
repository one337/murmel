package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/leonelquinteros/gotext"
)

// wrappingEllipses are the messages ending in "…" that stand in labels
// which can wrap (texts, row titles and tooltips, not buttons and menus).
var wrappingEllipses = []string{
	"Reconnecting to %s…",
	"Reconnecting…",
	"Checking the server…",
	"Loading the channel's permissions…",
	"Creating the certificate…",
	"Encrypting the backup…",
	"Opening the file…",
	"Importing the certificate…",
	"Looking for a keyring…",
	"Add member…",
}

// A translation that has a space before "…" uses a no-break space where
// the text can wrap, so "…" never stands alone on a line.
func TestTranslationsKeepTheEllipsisOnTheLine(t *testing.T) {
	files, err := filepath.Glob("../../po/*.po")
	if err != nil || len(files) == 0 {
		t.Fatalf("no translations found: %v", err)
	}
	for _, path := range files {
		entries, err := readPO(path)
		if err != nil {
			t.Fatal(err)
		}
		found := map[string]bool{}
		for _, e := range entries {
			found[e.id] = true
		}
		for _, id := range wrappingEllipses {
			if !found[id] {
				t.Errorf("%s: no message %q", path, id)
			}
		}
		for _, e := range entries {
			for _, id := range wrappingEllipses {
				if e.id == id && strings.Contains(strings.Join(e.str, "\n"), " …") {
					t.Errorf("%s:%d: %q needs a no-break space (U+00A0) before …", path, e.line, e.str)
				}
			}
		}
	}
}

// lastLine is the last line of l as it is laid out (main loop only).
func lastLine(l *gtk.Label) string {
	layout := l.Layout()
	line := layout.LineReadonly(layout.LineCount() - 1)
	return strings.TrimSpace(layout.Text()[line.StartIndex() : line.StartIndex()+line.Length()])
}

// On the start page in German, however long the server's name is, "…"
// never stands alone on the last line of a 360 px wide window.
func TestGTKReconnectEllipsisStaysOnTheLine(t *testing.T) {
	needGTK(t)
	if _, err := exec.LookPath("msgfmt"); err != nil {
		t.Skip("msgfmt not installed")
	}
	mo := filepath.Join(t.TempDir(), "de", "LC_MESSAGES", "murmel.mo")
	if err := os.MkdirAll(filepath.Dir(mo), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("msgfmt", "-o", mo, "../../po/de.po").CombinedOutput(); err != nil {
		t.Fatalf("msgfmt: %v\n%s", err, out)
	}
	lib, lang, dom := gotext.GetLibrary(), gotext.GetLanguage(), gotext.GetDomain()
	var win *gtk.Window
	var page *startPage
	onMain(func() {
		gotext.Configure(filepath.Dir(filepath.Dir(filepath.Dir(mo))), "de", "murmel")
		page = newStartPage()
		win = gtk.NewWindow()
		win.SetDefaultSize(360, 600)
		win.SetChild(page.page)
		win.Present()
	})
	t.Cleanup(func() {
		onMain(func() {
			page.close()
			win.Destroy()
			gotext.Configure(lib, lang, dom)
		})
	})
	wrapped := false
	for n := 1; n <= 40; n++ {
		server := strings.Repeat("n", n)
		onMain(func() { page.waiting(server, time.Now()) })
		var label *gtk.Label
		waitMain(t, "the text for "+server, func() bool {
			label = labelContaining(page.page, " "+server+" ")
			return label != nil && label.Width() > 0
		})
		var frames int // laid out anew after two
		onMain(func() {
			label.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool { frames++; return frames < 2 })
			label.QueueDraw()
		})
		waitMain(t, "two frames", func() bool { return frames >= 2 })
		onMain(func() {
			if label.Width() > 360 {
				t.Errorf("the text is %d px wide", label.Width())
			}
			wrapped = wrapped || label.Layout().LineCount() > 1
			if last := lastLine(label); !strings.HasSuffix(last, "…") || last == "…" {
				t.Errorf("last line %q with a name of %d letters", last, n)
			}
		})
	}
	if !wrapped {
		t.Error("the text never wrapped")
	}
}

// labelContaining finds the label below w whose text contains text (main
// loop only).
func labelContaining(w gtk.Widgetter, text string) *gtk.Label {
	if l, ok := w.(*gtk.Label); ok && strings.Contains(l.Text(), text) {
		return l
	}
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if l := labelContaining(c, text); l != nil {
			return l
		}
	}
	return nil
}
