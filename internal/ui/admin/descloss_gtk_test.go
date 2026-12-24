package admin

import (
	"strings"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/ui/atspitest"
	"github.com/one337/murmel/internal/ui/richedit"
)

const (
	lossHTML    = `<p>Rules: <u>be nice</u>, <span style="color:#ff0000">no spam</span></p>`
	lossWarning = "Not everything is kept when you edit\nIf you change the description, it loses underlining and colors. The text stays."
)

// The warning stands above the editor, names what is lost and has no close
// button; a description the editor keeps has none.
func TestGTKDescriptionLossWarning(t *testing.T) {
	needGTK(t)
	for _, tt := range []struct{ html, want string }{
		{"", ""},
		{`<h2 style=" margin-left:0px;"><b><span style="font-size:x-large">Rules</span></b></h2><a href="https://example.org/"><span style="color:#0b8eb2">Link</span></a>`, ""},
		{`<u>a</u>`, "Not everything is kept when you edit\nIf you change the description, it loses underlining. The text stays."},
		{lossHTML, lossWarning},
		{lossHTML + `<hr/>`, "Not everything is kept when you edit\nIf you change the description, it loses underlining, colors and separator lines. The text stays."},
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

// Every kind of loss has a name of its own.
func TestLossNames(t *testing.T) {
	seen := map[string]bool{}
	for l := richedit.LostUnderline; l <= richedit.LostLinks; l++ {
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
