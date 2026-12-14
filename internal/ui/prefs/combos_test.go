package prefs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/audio/audiotest"
	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/certs"
	"github.com/one337/murmel/internal/i18n"
	"github.com/one337/murmel/internal/settings"
)

// allOfType returns every widget of the GType name inside w, also on
// pages that are not shown.
func allOfType(w gtk.Widgetter, name string) []gtk.Widgetter {
	var found []gtk.Widgetter
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if coreglib.BaseObject(c).TypeFromInstance().Name() == name {
			found = append(found, c)
		}
		found = append(found, allOfType(c, name)...)
	}
	return found
}

// preferences shows the Preferences dialog in a window.
func preferences(t *testing.T, st settings.Settings) *Window {
	t.Helper()
	return preferencesOn(t, st, bus.New(nil))
}

// preferencesOn is preferences with the application bus b.
func preferencesOn(t *testing.T, st settings.Settings, b *bus.Bus) *Window {
	t.Helper()
	mgr, err := certs.NewManager(certs.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	win := testWindow(t)
	var pw *Window
	onMain(func() {
		pw = New(st, mgr, fixedPasswords{}, nil, audiotest.Opener{}, b, nil)
		pw.Present(win)
	})
	t.Cleanup(func() { onMain(func() { pw.ForceClose() }) })
	return pw
}

// Every selection row in Preferences shows its value as the subtitle, so
// that all of them have one form and no value is cut beside the title.
func TestGTKEverySelectionRowShowsItsValueBelow(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	st.SetSoundsEnabled(true)
	pw := preferences(t, st)
	var rows []gtk.Widgetter
	onMain(func() { rows = allOfType(pw, "AdwComboRow") })
	// Default identity, input device, noise suppression, transmit, audio
	// per packet, output device, language, style, user overview, quick
	// connections, and the event sounds.
	if len(rows) < 10 {
		t.Fatalf("%d selection rows, want at least 10", len(rows))
	}
	onMain(func() {
		for _, w := range rows {
			row := coreglib.BaseObject(w).Cast().(*adw.ComboRow)
			want := ""
			if item, ok := row.SelectedItem().Cast().(*gtk.StringObject); ok {
				want = item.String()
			}
			if !row.UseSubtitle() || row.Subtitle() != want {
				t.Errorf("row %q: use-subtitle %v, subtitle %q; want the value %q below the title",
					row.Title(), row.UseSubtitle(), row.Subtitle(), want)
			}
		}
	})
}

// The Sending group describes the chosen way of sending; the row itself
// shows the choice.
func TestGTKSendingGroupFollowsTheMode(t *testing.T) {
	needGTK(t)
	pw := preferences(t, settings.NewMemory())
	var mode *adw.ComboRow
	var group *adw.PreferencesGroup
	onMain(func() {
		for _, w := range allOfType(pw, "AdwComboRow") {
			if r := coreglib.BaseObject(w).Cast().(*adw.ComboRow); r.Title() == i18n.Tr("Transmit") {
				mode = r
			}
		}
		for _, w := range allOfType(pw, "AdwPreferencesGroup") {
			if g := coreglib.BaseObject(w).Cast().(*adw.PreferencesGroup); g.Title() == i18n.Tr("Sending") {
				group = g
			}
		}
	})
	if mode == nil || group == nil {
		t.Fatalf("Transmit row found %v, Sending group found %v", mode != nil, group != nil)
	}
	onMain(func() {
		for i, want := range []struct{ value, description string }{
			{i18n.Tr("On Voice Activity"), i18n.Tr("When your voice is louder than the activation threshold")},
			{i18n.Tr("Push-to-Talk"), i18n.Tr("No key yet: set it up under General → Global Shortcuts")},
			{i18n.Tr("Continuously"), i18n.Tr("All the time, whatever the level")},
		} {
			mode.SetSelected(uint(i))
			if mode.Subtitle() != want.value || group.Description() != want.description {
				t.Errorf("choice %d: row subtitle %q, group description %q; want %q and %q",
					i, mode.Subtitle(), group.Description(), want.value, want.description)
			}
		}
	})
}

// When the certificates cannot be read, the Client Certificate group says
// so in its description; the default identity row keeps showing its value.
func TestGTKUnreadableCertificatesNotedInTheGroup(t *testing.T) {
	needGTK(t)
	dir := t.TempDir()
	// A file where the certificates' folder belongs: listing fails.
	if err := os.WriteFile(filepath.Join(dir, "identities"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := certs.NewManager(certs.WithDataDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.List(); err == nil {
		t.Fatal("listing the certificates did not fail")
	}
	win := testWindow(t)
	var pw *adw.PreferencesDialog
	onMain(func() {
		pw = adw.NewPreferencesDialog()
		page, _ := identityPage(settings.NewMemory(), mgr, pw)
		pw.Add(page)
		pw.Present(win)
	})
	t.Cleanup(func() { onMain(func() { pw.ForceClose() }) })
	onMain(func() {
		for _, w := range allOfType(pw, "AdwPreferencesGroup") {
			g := coreglib.BaseObject(w).Cast().(*adw.PreferencesGroup)
			if g.Title() != i18n.Tr("Client Certificate") {
				continue
			}
			if d := g.Description(); d != i18n.Tr("Your certificates could not be read.") {
				t.Errorf("group description %q", d)
			}
			for _, r := range allOfType(g, "AdwComboRow") {
				row := coreglib.BaseObject(r).Cast().(*adw.ComboRow)
				if row.Subtitle() != i18n.Tr("Anonymous") {
					t.Errorf("row subtitle %q, want the value %q", row.Subtitle(), i18n.Tr("Anonymous"))
				}
			}
			return
		}
		t.Error("no Client Certificate group")
	})
}
