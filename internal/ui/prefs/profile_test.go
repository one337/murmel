package prefs

import (
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/settings"
)

// under returns the first widget of type T in w for which ok holds.
func under[T gtk.Widgetter](w gtk.Widgetter, ok func(T) bool) (found T, has bool) {
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if x, is := coreglib.BaseObject(c).Cast().(T); is && ok(x) {
			return x, true
		}
		if x, has := under(c, ok); has {
			return x, true
		}
	}
	return found, false
}

// The default username shows as saved, and typing changes the setting,
// without spaces around it, and the initials of the default avatar.
func TestGTKDefaultUsername(t *testing.T) {
	needGTK(t)
	mgr, err := certs.NewManager(certs.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	onMain(func() {
		st := settings.NewMemory()
		st.SetDefaultUsername("Alex")
		page, _ := identityPage(st, mgr, adw.NewPreferencesDialog())
		name, ok := under(page, func(r *adw.EntryRow) bool { return r.Title() == "Default username (optional)" })
		if !ok {
			t.Error("no row for the default username")
			return
		}
		avatar, _ := under(page, func(*adw.Avatar) bool { return true })
		if name.Text() != "Alex" || avatar.Text() != "Alex" {
			t.Errorf("shows %q, avatar for %q, want Alex", name.Text(), avatar.Text())
		}
		name.SetText(" Ben ")
		if got := st.DefaultUsername(); got != "Ben" || avatar.Text() != "Ben" {
			t.Errorf("saved %q, avatar for %q, want Ben", got, avatar.Text())
		}
		name.SetText("")
		if got := st.DefaultUsername(); got != "" {
			t.Errorf("saved %q after emptying the row", got)
		}
	})
}
