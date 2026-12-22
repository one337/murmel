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
		name, ok := under(page, func(r *adw.EntryRow) bool { return r.Title() == "Default username" })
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
	})
}

// Without a default username the row shows Murmel, greyed, and saves
// nothing; that is back as well once the emptied field is left. An own name
// is not greyed and stays.
func TestGTKDefaultUsernameNotChosen(t *testing.T) {
	needGTK(t)
	mgr, err := certs.NewManager(certs.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	st := settings.NewMemory()
	var win *adw.Window
	var dialog *adw.PreferencesDialog
	var name *adw.EntryRow
	var profile *adw.PreferencesGroup
	var avatar *adw.Avatar
	onMain(func() {
		dialog = adw.NewPreferencesDialog()
		page, _ := identityPage(st, mgr, dialog)
		dialog.Add(page)
		win = adw.NewWindow()
		win.SetContent(adw.NewBin())
		win.Present()
		dialog.Present(win)
		name, _ = under(page, func(r *adw.EntryRow) bool { return r.Title() == "Default username" })
		profile, _ = under(page, func(g *adw.PreferencesGroup) bool { return g.Title() == "Profile" })
		avatar, _ = under(page, func(*adw.Avatar) bool { return true })
	})
	defer onMain(func() { win.Destroy() })
	if name == nil || profile == nil || avatar == nil {
		t.Fatal("no row for the default username")
	}
	check := func(when, text, saved string, grey bool) {
		t.Helper()
		onMain(func() {
			if name.Text() != text || avatar.Text() != text || st.DefaultUsername() != saved || name.HasCSSClass("standard-name") != grey {
				t.Errorf("%s: shows %q, avatar for %q, grey %v, saved %q; want %q, %v, %q", when, name.Text(), avatar.Text(), name.HasCSSClass("standard-name"), st.DefaultUsername(), text, grey, saved)
			}
		})
	}
	focused := func() bool { return name.StateFlags()&gtk.StateFlagFocusWithin != 0 } // main loop only
	enter := func() {
		t.Helper()
		onMain(func() {
			for range 5 { // from below the avatar's buttons come first
				if profile.ChildFocus(gtk.DirTabBackward); focused() {
					return
				}
			}
		})
		waitFor(t, "the focus in the field", focused)
	}
	leave := func() {
		t.Helper()
		onMain(func() { profile.ChildFocus(gtk.DirTabForward) })
		waitFor(t, "the focus out of the field", func() bool { return !focused() })
	}
	waitFor(t, "the page", func() bool { return name.Mapped() })
	check("at first", "Murmel", "", true)
	enter()
	onMain(func() { name.SetText("Ben") })
	leave()
	check("an own name", "Ben", "Ben", false)
	enter()
	onMain(func() { name.SetText("") })
	check("emptied", "", "", false)
	leave()
	check("emptied and left", "Murmel", "", true)
}
