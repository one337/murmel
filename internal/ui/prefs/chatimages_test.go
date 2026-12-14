package prefs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/one337/murmel/internal/bus"
	"github.com/one337/murmel/internal/settings"
)

// imageRows finds the rows of the Images group in pw (main loop only).
func imageRows(t *testing.T, pw gtk.Widgetter) (save *adw.ComboRow, folder *adw.ActionRow, choose *gtk.Button, warning *gtk.Image) {
	t.Helper()
	for _, w := range allOfType(pw, "AdwComboRow") {
		if row := coreglib.BaseObject(w).Cast().(*adw.ComboRow); row.Title() == "Save Images" {
			save = row
		}
	}
	for _, w := range allOfType(pw, "AdwActionRow") {
		if row := coreglib.BaseObject(w).Cast().(*adw.ActionRow); row.Title() == "Folder" {
			folder = row
		}
	}
	if save == nil || folder == nil {
		t.Fatal("the rows are missing")
	}
	choose = coreglib.BaseObject(allOfType(folder, "GtkButton")[0]).Cast().(*gtk.Button)
	warning = coreglib.BaseObject(allOfType(folder, "GtkImage")[0]).Cast().(*gtk.Image)
	return save, folder, choose, warning
}

// answerFolder makes the folder dialog answer with *path and counts how
// often it is asked.
func answerFolder(t *testing.T, path *string) *int {
	t.Helper()
	asked := 0
	old := chooseFolder
	chooseFolder = func(_ gtk.Widgetter, _ string, done func(string)) { asked++; done(*path) }
	t.Cleanup(func() { onMain(func() { chooseFolder = old }) })
	return &asked
}

// Saving images needs a folder: choosing anything but Off asks for one at
// once, and without an answer it is off again. With a folder the choice
// counts at once, and Off keeps the folder.
func TestGTKChatImagesAskForAFolder(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	answer := ""
	asked := answerFolder(t, &answer)
	pw := preferences(t, st)
	dir := t.TempDir()
	onMain(func() {
		save, folder, choose, warning := imageRows(t, pw)
		check := func(what string, selected uint, subtitle string, sensitive bool, stored, path string, questions int) {
			t.Helper()
			if save.Selected() != selected || folder.Subtitle() != subtitle || folder.Sensitive() != sensitive || warning.Visible() {
				t.Errorf("%s: choice %d, folder %q, can be used %v, warning %v", what, save.Selected(), folder.Subtitle(), folder.Sensitive(), warning.Visible())
			}
			if st.ChatImagesSave() != stored || st.ChatImagesFolder() != path || *asked != questions {
				t.Errorf("%s: stored %q in %q after %d questions, want %q in %q after %d",
					what, st.ChatImagesSave(), st.ChatImagesFolder(), *asked, stored, path, questions)
			}
		}
		check("at first", 0, "None chosen", false, "off", "", 0)
		save.SetSelected(3)
		check("cancelled", 0, "None chosen", false, "off", "", 1)
		answer = dir
		save.SetSelected(1)
		check("folder chosen", 1, shownFolder(dir), true, "received", dir, 2)
		save.SetSelected(2)
		check("another choice", 2, shownFolder(dir), true, "sent", dir, 2)
		answer = ""
		choose.Emit("clicked")
		check("other folder cancelled", 2, shownFolder(dir), true, "sent", dir, 3)
		save.SetSelected(0)
		check("off", 0, shownFolder(dir), false, "off", dir, 3)
		save.SetSelected(3)
		check("on again", 3, shownFolder(dir), true, "all", dir, 3)
	})
	// Left on without a folder by something else, it is off once a
	// question for the folder is cancelled.
	st.SetChatImagesSave("all")
	st.SetChatImagesFolder("")
	other := preferences(t, st)
	answer = ""
	onMain(func() {
		save, _, _, _ := imageRows(t, other)
		save.SetSelected(1)
		if save.Selected() != 0 || st.ChatImagesSave() != "off" {
			t.Errorf("cancelled: choice %d, stored %q; want off", save.Selected(), st.ChatImagesSave())
		}
	})
}

// A folder that cannot be used is named as such in its row, as soon as an
// image could not be saved, and no longer once it can be used.
func TestGTKChatImagesFolderNotUsable(t *testing.T) {
	needGTK(t)
	st := settings.NewMemory()
	dir := filepath.Join(t.TempDir(), "pictures")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st.SetChatImagesSave("all")
	st.SetChatImagesFolder(dir)
	b := bus.New(nil)
	pw := preferencesOn(t, st, b)
	var folder *adw.ActionRow
	var warning *gtk.Image
	onMain(func() { _, folder, _, warning = imageRows(t, pw) })
	state := func(bad bool) func() bool {
		return func() bool {
			return warning.Visible() == bad && strings.HasPrefix(folder.Subtitle(), shownFolder(dir)) &&
				strings.HasSuffix(folder.Subtitle(), "cannot save images here") == bad
		}
	}
	waitFor(t, "the folder", state(false))
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	b.Emit(bus.ChatImagesNotSaved{})
	waitFor(t, "the warning", state(true))
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	answer := dir
	answerFolder(t, &answer)
	onMain(func() {
		_, _, choose, _ := imageRows(t, pw)
		choose.Emit("clicked")
	})
	waitFor(t, "the warning gone", state(false))
}

func TestShownFolder(t *testing.T) {
	t.Setenv("HOME", "/home/alice")
	old := hostPath
	t.Cleanup(func() { hostPath = old })
	const shared = "/run/user/1000/doc/a1b2c3/Murmel"
	for _, tt := range []struct{ path, host, want string }{
		{"/home/alice/Pictures/Murmel", "", "~/Pictures/Murmel"},
		{"/mnt/disk/Murmel", "", "/mnt/disk/Murmel"},
		{shared, "/home/alice/Pictures/Murmel", "~/Pictures/Murmel"},
		{shared, "", "Murmel"},
	} {
		hostPath = func(string) string { return tt.host }
		if got := shownFolder(tt.path); got != tt.want {
			t.Errorf("%s (really %q) shown as %q, want %q", tt.path, tt.host, got, tt.want)
		}
	}
}
