package admin

import (
	"strings"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/atspitest"
	"github.com/one337/murmel/internal/ui/richedit"
)

const (
	lossHTML    = `<p>Rules: <span style="background-color:#ffff00">be nice</span>, <font face="Serif">no spam</font></p>`
	lossWarning = "Not everything is kept when you edit\nIf you change a paragraph with background colors or fonts, it loses them. The text stays."
)

// The warning stands above the editor, names what is lost and has no close
// button; a description the editor keeps has none.
func TestGTKDescriptionLossWarning(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct{ html, want string }{
		{"", ""},
		{`<h2 style=" margin-left:0px;"><b><span style="font-size:x-large">Rules</span></b></h2><a href="https://example.org/"><span style="color:#0b8eb2">Link</span></a>`, ""},
		{`<u>a</u><span style="color:red;font-size:20pt">b</span>`, ""},
		{`<font face="Serif">a</font>`, "Not everything is kept when you edit\nIf you change a paragraph with fonts, it loses them. The text stays."},
		{lossHTML, lossWarning},
		{lossHTML + `<hr/><table><tr><td>a</td><td>b</td></tr></table>`, lossWarning},
		{`<table><tr><td>a</td><td><pre>b</pre></td></tr></table>`, "Not everything is kept when you edit\nIf you change a paragraph with fonts, it loses them. The text stays."},
		{`<ol><li><pre>a</pre><ol><li>b</li></ol></li></ol>`, "Not everything is kept when you edit\nIf you change a paragraph with fonts, it loses them. The text stays."},
	} {
		x := openDiscardEditor(t, bus.ChannelInfo{Name: "Lobby", Description: tt.html}, 900)
		onMain(func() {
			row := x.e.desc.losses
			if got := row.Text(); got != tt.want {
				t.Errorf("%s: warning %q, want %q", tt.html, got, tt.want)
			}
			if row.Widget().Visible() != (tt.want != "") {
				t.Errorf("%s: row shown %v", tt.html, row.Widget().Visible())
			}
			next := row.Widget().NextSibling()
			if next == nil || coreglib.BaseObject(next).Native() != coreglib.BaseObject(x.e.desc.layout).Native() {
				t.Errorf("%s: the warning is not right above the editor", tt.html)
			}
			if buttonWithTooltip(row.Widget(), "Close") != nil {
				t.Errorf("%s: the warning has a close button", tt.html)
			}
		})
	}
}

// A table is put into a description with the button in the toolbar and
// saved with what was written into it; the toolbar fits a narrow window.
func TestGTKDescriptionWithATable(t *testing.T) {
	needGTK(t)
	onMain(func() {
		sheet := gtk.NewCSSProvider()
		sheet.LoadFromPath("../../../data/style.css")
		display := gdk.DisplayGetDefault()
		gtk.StyleContextAddProviderForDisplay(display, sheet, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		t.Cleanup(func() { onMain(func() { gtk.StyleContextRemoveProviderForDisplay(display, sheet) }) })
	})
	x := openDiscardEditor(t, bus.ChannelInfo{Name: "Lobby", Description: "Rules"}, 360)
	onMain(func() {
		for _, b := range x.e.desc.ed.FormatButtons() {
			if w := gtk.BaseWidget(b); !w.IsAncestor(x.e.desc.root) {
				t.Errorf("%s is not shown", w.TooltipText())
			}
		}
		b := buttonWithTooltip(x.e.desc.root, "Insert table (Ctrl+Shift+T)")
		if b == nil {
			t.Error("no button for a table")
			return
		}
		b.Emit("clicked")
		cell, ok := x.e.desc.root.Root().Focus().(*gtk.TextView)
		if !ok {
			t.Error("the focus is not in a cell")
			return
		}
		cell.Emit("insert-at-cursor", "Day")
		if got := x.e.desc.HTML(); !strings.Contains(got, "Rules") || !strings.Contains(got, "<tr><th>Day</th><th></th><th></th></tr>") {
			t.Errorf("the description is %s", got)
		}
		if w, _, _, _ := x.e.desc.root.Measure(gtk.OrientationHorizontal, -1); w > 336 {
			t.Errorf("the description needs %d px", w)
		}
	})
}

// Every kind of loss has a name of its own.
func TestLossNames(t *testing.T) {
	seen := map[string]bool{}
	for l := richedit.LostBackgrounds; l <= richedit.LostLinks; l++ {
		n := lossName(l)
		if n == "" || seen[n] {
			t.Errorf("kind %d is called %q", l, n)
		}
		seen[n] = true
	}
}

// Screen readers hear the warning once when the page opens, not while
// another page is shown, and get it with the text field.
func TestGTKDescriptionLossWarningOverATSPI(t *testing.T) {
	needGTK(t)
	if !atspitest.Own(t, "TestGTKDescriptionLossWarningOverATSPI") {
		return
	}
	// A first window, to listen before the editor opens.
	onMain(func() {
		win := gtk.NewWindow()
		win.Present()
		t.Cleanup(func() { onMain(win.Destroy) })
	})
	root := atspitest.Root(t)
	said := root.Announcements(t)
	x := openDiscardEditor(t, bus.ChannelInfo{Name: "Lobby", Description: lossHTML}, 900)
	show := func(page string) { onMain(func() { x.e.stack.SetVisibleChildName(page) }) }
	expect := func(n int, when string) {
		t.Helper()
		// Long enough for one that should not come.
		var got []string
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if got = said(); len(got) >= n {
				break
			}
		}
		time.Sleep(300 * time.Millisecond)
		if got = said(); len(got) != n || n > 0 && got[0] != lossWarning {
			t.Fatalf("%s: announced %q, want the warning %d times", when, got, n)
		}
	}
	expect(0, "page General")
	show(PageDescription)
	expect(1, "page Description")
	found := false
	for _, n := range root.Find("text box", "") {
		found = found || n.Showing() && strings.HasPrefix(n.Description(), lossWarning)
	}
	if !found {
		t.Error("the text field is not described with the warning")
	}
	show(PageGeneral)
	show(PageDescription)
	expect(1, "the page again")
}

// Saving a changed description sends the paragraphs left alone as they
// were, with what the editor does not know.
func TestGTKDescriptionSavesUntouchedParagraphs(t *testing.T) {
	needGTK(t)
	x := openDiscardEditor(t, bus.ChannelInfo{Name: "Lobby", Description: lossHTML + `<p>See you</p>`}, 900)
	onMain(func() {
		x.e.stack.SetVisibleChildName(PageDescription)
		if x.e.desc.Changed() {
			t.Error("changed after loading")
		}
		b := x.e.desc.ed.Buffer()
		b.PlaceCursor(b.EndIter())
		x.e.desc.ed.View().Emit("insert-at-cursor", " there")
		x.e.saveBtn.Emit("clicked")
	})
	edits, _ := x.sent()
	if len(edits) != 1 || edits[0].Description == nil {
		t.Fatalf("sent %+v, want one description", edits)
	}
	if got, want := *edits[0].Description, lossHTML+`<p>See you there</p>`; got != want {
		t.Errorf("sent\n%s\nwant\n%s", got, want)
	}
}
