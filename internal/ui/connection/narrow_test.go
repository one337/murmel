package connection

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
	"github.com/one337/murmel/internal/ui"
)

// labelOf returns the label inside w that shows text (on screen or not).
func labelOf(w gtk.Widgetter, text string) *gtk.Label {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if l, ok := coreglib.BaseObject(c).Cast().(*gtk.Label); ok && l.Text() == text {
			return l
		}
		if l := labelOf(c, text); l != nil {
			return l
		}
	}
	return nil
}

// narrowManager opens the Server Manager with entries in a window of the
// narrowest width; certsDir is the certificates' data folder.
func narrowManager(t *testing.T, certsDir string, entries ...settings.ServerEntry) (*Controller, *adw.Dialog, *connectForm, *savedList) {
	t.Helper()
	c, _ := newPasswordTestController(t)
	mgr, err := certs.NewManager(certs.WithDataDir(certsDir))
	if err != nil {
		t.Fatal(err)
	}
	c.certs = mgr
	c.settings.SetServers(entries)
	var d *adw.Dialog
	var f *connectForm
	var s *savedList
	onMain(func() {
		win := adw.NewWindow()
		win.SetDefaultSize(360, 600)
		win.Present()
		t.Cleanup(func() { onMain(func() { win.Destroy() }) })
		d, f, s = c.newConnectDialog(ui.ConnectRequest{})
		d.Present(win)
	})
	return c, d, f, s
}

// In the narrowest window, a saved connection's long name wraps to a
// second line instead of being cut; only beyond two lines it is cut.
func TestGTKSavedNamesWrapToTwoLines(t *testing.T) {
	needGTK(t)
	long := "Game night with the whole guild and its friends"
	longer := strings.Repeat("A very long label for a saved server ", 4)
	user := "a-rather-long-username-of-a-guild-member"
	a := settings.ServerEntry{Name: user + "@127.0.0.1:1", Host: "127.0.0.1", Port: 1, Username: user, Label: long}
	b := settings.ServerEntry{Name: "v@127.0.0.1:2", Host: "127.0.0.1", Port: 2, Username: "v", Label: longer}
	_, _, _, s := narrowManager(t, t.TempDir(), a, b)
	type shown struct {
		lines int
		cut   bool
	}
	get := func(e settings.ServerEntry, title string) (shown, bool) {
		var got shown
		ok := false
		onMain(func() {
			r := s.rowFor(accountOf(e))
			if r == nil {
				return
			}
			if l := labelOf(r.row, title); l != nil && l.Mapped() && l.Width() > 0 {
				got, ok = shown{l.Layout().LineCount(), l.Layout().IsEllipsized()}, true
			}
		})
		return got, ok
	}
	_, sub := rowTitles(a)
	eventually(t, "both rows laid out", func() bool {
		_, okS := get(a, sub)
		_, okA := get(a, long)
		_, okB := get(b, longer)
		return okA && okB && okS
	})
	if got, _ := get(a, sub); got.lines != 2 || got.cut {
		t.Errorf("%q: %d lines, cut %v; want it wrapped to 2 lines in full", sub, got.lines, got.cut)
	}
	if got, _ := get(a, long); got.lines != 2 || got.cut {
		t.Errorf("%q: %d lines, cut %v; want it wrapped to 2 lines in full", long, got.lines, got.cut)
	}
	if got, _ := get(b, longer); got.lines != 2 || !got.cut {
		t.Errorf("%q: %d lines, cut %v; want 2 lines, then cut", longer, got.lines, got.cut)
	}
}

// The certificate row shows the chosen certificate as its subtitle; a
// note about the certificates is the Identity group's description.
func TestGTKCertificateValueAndNote(t *testing.T) {
	needGTK(t)
	_, _, f, _ := narrowManager(t, t.TempDir())
	onMain(func() {
		if got, want := f.identityRow.Subtitle(), i18n.Tr("None (anonymous)"); !f.identityRow.UseSubtitle() || got != want {
			t.Errorf("certificate row subtitle %q, want the value %q", got, want)
		}
		if d := f.account.Description(); d != "" {
			t.Errorf("Identity description %q without a note", d)
		}
	})

	dir := t.TempDir()
	// A file where the certificates' folder belongs: listing fails.
	if err := os.WriteFile(filepath.Join(dir, "identities"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, f, _ = narrowManager(t, dir)
	onMain(func() {
		if got, want := f.account.Description(), i18n.Tr("Your certificates could not be read."); got != want {
			t.Errorf("Identity description %q, want %q", got, want)
		}
		if got, want := f.identityRow.Subtitle(), i18n.Tr("None (anonymous)"); got != want {
			t.Errorf("certificate row subtitle %q, want the value %q", got, want)
		}
	})
}
